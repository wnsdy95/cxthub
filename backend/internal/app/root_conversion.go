package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
	"github.com/wnsdy95/cxthub/backend/internal/ports/inbound"
	"github.com/wnsdy95/cxthub/backend/internal/ports/outbound"
)

// Converting the conversation documents stored in the earlier manifest-root
// format (cxt-manifest-sha256-v1) into the format the server reads.
//
// A manifest-root document is the envelope of a conversation and the chunks
// of its events, cut at the same places as the chunks of the document the
// server reads: the same chunks, held already. The document the server reads
// is those chunks inside {"envelope":…,"events":[…]}, named by the hash of
// those bytes, exactly what a cxt uploading the same conversation today names
// it. So converting one uploads no chunk and changes no event: the document
// is published through the job an upload uses, and each stored report that
// names the root document is pointed at it instead, the root document then
// deleted as a report replacing it deletes it.

// RootConversionOptions are how one document is converted.
type RootConversionOptions struct {
	// Apply converts; without it nothing is written, and the answer says
	// what converting would do.
	Apply bool
	// Wait bounds how long the job that publishes the document may take.
	Wait time.Duration
	// Poll is how long to wait between looks at that job.
	Poll time.Duration
}

// RootConversion says what was done with one document. It holds counts and
// hashes only, never the conversation.
type RootConversion struct {
	Repo   domain.ContentHash `json:"repo"`
	Root   domain.ContentHash `json:"root"`
	Legacy domain.ContentHash `json:"legacy,omitempty"`
	// LegacyHeld says the converted document was held already.
	LegacyHeld  bool  `json:"legacy_held,omitempty"`
	Chunks      int   `json:"chunks"`
	StreamBytes int64 `json:"stream_bytes"`
	Events      int64 `json:"events"`
	Parts       int   `json:"parts"`
	// Sessions is the number of reports pointed at the converted document.
	Sessions int `json:"sessions"`
	// NUL counts the NUL characters the events may hold; search leaves them
	// out of an event's text.
	NUL int `json:"nul_suspect,omitempty"`
	// State is would-convert, converted, skip:<why> (left as it is, to try
	// again) or failed:<why> (left as it is, for a person to look at).
	State string `json:"state"`
}

// RootConversionTarget is a store converting documents can use.
func (s *Service) RootConversionTarget() (outbound.RootConversionStore, error) {
	target, ok := s.meta.(outbound.RootConversionStore)
	if !ok || !rootAdapterPresent(target) {
		return nil, fmt.Errorf("%w: converting documents needs the PostgreSQL store", domain.ErrValidation)
	}
	return target, nil
}

// rootConversionContext is the server's own account, declaring every
// document format this server knows, as its document worker does.
func (s *Service) rootConversionContext(ctx context.Context) context.Context {
	supported := s.DocumentIdentitiesSupported()
	ctx = inbound.WithDocumentIdentities(inbound.WithSystemActor(ctx), supported)
	return outbound.WithDocumentIdentityCompatibility(ctx, inbound.DocumentIdentities(ctx), supported)
}

// ConvertRootDocument converts one document named by stored reports. The
// worker is the document worker of this process: the API that would take the
// job may be asleep. A failure to reach the database is an error; anything
// wrong with the document itself is its State, and nothing is changed.
func (s *Service) ConvertRootDocument(ctx context.Context, worker interface {
	Process(context.Context, int) error
}, item domain.RootConversionItem, options RootConversionOptions) (RootConversion, error) {
	out := RootConversion{Repo: item.Repo, Root: item.Root, Parts: item.Parts}
	if err := validateHashes(item.Repo, item.Root); err != nil {
		return out, err
	}
	target, err := s.RootConversionTarget()
	if err != nil {
		return out, err
	}
	ctx = s.rootConversionContext(ctx)
	manifest, err := target.StoredRootManifest(ctx, item.Repo, item.Root)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		out.State = "skip:root-not-held"
		return out, nil
	case errors.Is(err, domain.ErrIntegrity) || errors.Is(err, domain.ErrValidation) || errors.Is(err, domain.ErrConversationManifest):
		out.State = "failed:root-manifest"
		return out, nil
	case err != nil:
		return out, err
	}
	out.Chunks, out.StreamBytes, out.Events = len(manifest.Chunks), manifest.StreamBytes, manifest.EventCount
	if int64(item.MinEvents) != manifest.EventCount || int64(item.MaxEvents) != manifest.EventCount {
		out.State = "failed:report-events"
		return out, nil
	}
	if rootConversionNULs(nil, manifest.Envelope) > 0 {
		// The envelope is kept as JSON the database checks, which cannot
		// hold the character; such a document is left for a person.
		out.State = "failed:nul-in-envelope"
		return out, nil
	}
	legacy, nul, err := s.rootConversionHash(ctx, item.Repo, manifest)
	if errors.Is(err, domain.ErrIntegrity) || errors.Is(err, domain.ErrNotFound) {
		out.State = "failed:chunks"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Legacy, out.NUL = legacy, nul
	events, err := target.ConvertedDocEvents(ctx, item.Repo, legacy)
	switch {
	case err == nil:
		out.LegacyHeld = true
	case errors.Is(err, domain.ErrNotFound):
	case errors.Is(err, domain.ErrUnsupportedDocumentIdentity):
		out.State = "failed:legacy-is-root"
		return out, nil
	default:
		return out, err
	}
	if !options.Apply {
		out.State = "would-convert"
		return out, nil
	}
	if !out.LegacyHeld {
		state, err := s.publishConvertedDoc(ctx, worker, item.Repo, legacy, manifest, options)
		if err != nil || state != "" {
			out.State = state
			return out, err
		}
		if events, err = target.ConvertedDocEvents(ctx, item.Repo, legacy); errors.Is(err, domain.ErrNotFound) {
			out.State = "failed:legacy-not-readable"
			return out, nil
		} else if err != nil {
			return out, err
		}
	}
	if events != manifest.EventCount {
		out.State = "failed:legacy-events"
		return out, nil
	}
	out.Sessions, out.State, err = s.repointRootReports(ctx, target, item.Repo, item.Root, legacy)
	return out, err
}

// rootConversionHash reads the root's chunks one at a time, checking each,
// and hashes the document they make in the format the server reads.
func (s *Service) rootConversionHash(ctx context.Context, repo domain.ContentHash, manifest domain.ConversationManifest) (domain.ContentHash, int, error) {
	sum := sha256.New()
	sum.Write([]byte(`{"envelope":`))
	sum.Write(manifest.Envelope)
	sum.Write([]byte(`,"events":[`))
	var carry []byte
	nul := 0
	var streamed int64
	for _, chunk := range manifest.Chunks {
		body, err := s.blobs.GetChunk(ctx, repo, chunk.Hash)
		if err != nil {
			return "", 0, err
		}
		if int64(len(body)) != chunk.Bytes || domain.HashContent(body) != chunk.Hash {
			return "", 0, fmt.Errorf("%w: chunk %s of the root document", domain.ErrIntegrity, chunk.Hash)
		}
		streamed += chunk.Bytes
		sum.Write(body)
		nul += rootConversionNULs(carry, body)
		carry = append(carry[:0], body[max(0, len(body)-rootConversionCarry):]...)
	}
	if streamed != manifest.StreamBytes {
		return "", 0, fmt.Errorf("%w: the root document's chunks are not its stream", domain.ErrIntegrity)
	}
	sum.Write([]byte(`]}`))
	return domain.ContentHash("sha256:" + hex.EncodeToString(sum.Sum(nil))), nul, nil
}

// The character NUL is written \u0000 in the canonical JSON of an event; one
// written across two chunks is counted once, by keeping the end of the
// chunk before. A backslash written \\ before u0000 is text, not NUL.
const rootConversionCarry = 6

var rootConversionNUL = []byte(`\u0000`)

func rootConversionNULs(carry, body []byte) int {
	joined := append(append([]byte(nil), carry...), body...)
	count := 0
	for at := 0; ; {
		found := bytes.Index(joined[at:], rootConversionNUL)
		if found < 0 {
			return count
		}
		found += at
		escapes := 0
		for before := found - 1; before >= 0 && joined[before] == '\\'; before-- {
			escapes++
		}
		// One found wholly inside the carried end was counted with the chunk
		// it came from.
		if escapes%2 == 0 && found+len(rootConversionNUL) > len(carry) {
			count++
		}
		at = found + 1
	}
}

// publishConvertedDoc publishes the converted document through the job an
// upload uses, and runs the jobs itself until that one ends. It answers a
// State when the job did not complete.
func (s *Service) publishConvertedDoc(ctx context.Context, worker interface {
	Process(context.Context, int) error
}, repo, legacy domain.ContentHash, manifest domain.ConversationManifest, options RootConversionOptions) (string, error) {
	chunks := make([]domain.ContentHash, len(manifest.Chunks))
	for i, chunk := range manifest.Chunks {
		chunks[i] = chunk.Hash
	}
	status, err := s.SubmitDocFinalization(ctx, repo, domain.DocumentRepresentation{
		Hash: legacy, Identity: domain.DocumentIdentityLegacy, Format: domain.ChunkFormatV2, Envelope: manifest.Envelope, Chunks: chunks,
	})
	if errors.Is(err, domain.ErrValidation) || errors.Is(err, domain.ErrIntegrity) || errors.Is(err, domain.ErrForbidden) {
		return "failed:job-refused", nil
	}
	if err != nil {
		return "", err
	}
	jobs, err := s.docJobs()
	if err != nil {
		return "", err
	}
	wait, poll := options.Wait, options.Poll
	if wait <= 0 {
		wait = 15 * time.Minute
	}
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	deadline := time.Now().Add(wait)
	for {
		job, err := jobs.GetDocJob(ctx, repo, status.ID)
		if err != nil {
			return "", err
		}
		switch job.State {
		case "completed":
			return "", nil
		case "rejected":
			return "failed:job-rejected:" + job.Reason, nil
		}
		if time.Now().After(deadline) {
			return "skip:job-unfinished", nil
		}
		// The job may be another process's to run, or wait its turn behind
		// another repository's; this worker takes whichever is due.
		if err := worker.Process(ctx, 1); err != nil && ctx.Err() != nil {
			return "", ctx.Err()
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

// repointRootReports points every stored report naming the root document at
// the converted one, in one repository write, and deletes the root document
// when no report names it any more. Each report keeps everything else: its
// events, times, archive mark and commit links. When one report cannot be
// pointed at it (it names both, it changed since it was read, its lock is
// held), the write is undone as a whole and the document is left for the
// next run.
func (s *Service) repointRootReports(ctx context.Context, target outbound.RootConversionStore, repo, root, legacy domain.ContentHash) (int, string, error) {
	store, err := s.anchoredSessionStore()
	if err != nil {
		return 0, "", err
	}
	ctx = auditOperation(ctx, "anchored_session.converted")
	sessions, err := repositoryWrite(ctx, s, repo, func(bound context.Context) (int, error) {
		have, err := s.blobs.HasDocs(bound, repo, []domain.ContentHash{root})
		if err != nil {
			return 0, err
		}
		if len(have) == 0 {
			return 0, rootConversionLeft("skip:root-not-held")
		}
		names, err := target.LockAnchoredSessionsNaming(bound, repo, root)
		if err != nil {
			return 0, err
		}
		sessions := 0
		for _, name := range names {
			session, err := store.GetAnchoredSession(bound, repo, name.Provider, name.SessionID)
			if err != nil {
				return 0, err
			}
			next, changed := repointedBody(session.Body, root, legacy)
			if !changed {
				continue
			}
			if slices.Contains(session.Body.Content.Docs(), legacy) {
				return 0, rootConversionLeft("skip:names-both")
			}
			if next.Validate() != nil || !slices.Equal(next.CommitLinks(session.Provider, session.SessionID), session.Body.CommitLinks(session.Provider, session.SessionID)) {
				return 0, rootConversionLeft("failed:report")
			}
			hash, err := next.Hash()
			if err != nil {
				return 0, err
			}
			replaced := session
			replaced.Body, replaced.BodyHash, replaced.Revision = next, hash, session.Revision+1
			if err := target.ReplaceAnchoredSessionBody(bound, replaced, session.BodyHash); errors.Is(err, domain.ErrConflict) {
				return 0, rootConversionLeft("skip:changed")
			} else if err != nil {
				return 0, err
			}
			sessions++
		}
		if used, err := store.AnchoredContentInUse(bound, repo, root); err != nil {
			return 0, err
		} else if used {
			return 0, rootConversionLeft("skip:still-named")
		}
		return sessions, s.blobs.DeleteDoc(bound, repo, root)
	})
	var left rootConversionLeft
	var state interface{ SQLState() string }
	switch {
	case err == nil:
		return sessions, "converted", nil
	case errors.As(err, &left):
		return 0, string(left), nil
	case errors.As(err, &state) && (state.SQLState() == "55P03" || state.SQLState() == "57014"):
		// A lock another write holds, or a statement that took too long:
		// the API is busy with the repository.
		return 0, "skip:busy", nil
	default:
		return 0, "", err
	}
}

// rootConversionLeft undoes a repository write that leaves the document as
// it was, with the reason as its State.
type rootConversionLeft string

func (left rootConversionLeft) Error() string {
	return "the document is left as it was: " + string(left)
}

// repointedBody is the body with every part naming the root document naming
// the converted one, in the format the server reads, with the same events.
func repointedBody(body domain.AnchoredSessionBody, root, legacy domain.ContentHash) (domain.AnchoredSessionBody, bool) {
	body = body.Canonical()
	if body.Content == nil {
		return body, false
	}
	content := *body.Content
	content.Parts = slices.Clone(content.Parts)
	changed := false
	for i, part := range content.Parts {
		if part.Doc == root {
			content.Parts[i] = domain.AnchoredContentPart{Doc: legacy, Identity: domain.DocumentIdentityLegacy, Events: part.Events}
			changed = true
		}
	}
	body.Content = &content
	return body.Canonical(), changed
}
