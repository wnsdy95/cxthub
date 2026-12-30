package sessionrecords

// ContentVersion names what the readers make of the same records: which
// lines they convert and how the codecs mark them. It changes whenever a
// reader turns the same records into other events, and it is part of the
// content epoch, so a change makes every session's conversation be built
// once more.
//
// content-2: a Claude Code record is marked by who wrote it (the person, the
// tool, or another agent), the messages Claude Code queued while the agent
// worked are read with the record after them, a message from another Claude
// session is kept as a stub, a tool result keeps the mark that the tool
// refused or failed the call, and a session written into several files is
// read as one.
//
// content-3: a message from another Claude session keeps its words, in the
// frame that names the session, unless the repository's
// segments.peer_messages is off (the masking policy, which is part of the
// content epoch too, says which).
//
// content-4: a path is written relative to the repository checkout that
// holds it, and any other path under the home folder as ~/..., unless the
// repository's segments.hide_paths is off (the masking policy says which).
// It also reads the context Codex writes on the user's side (the
// environment context and the AGENTS.md instructions) as a notice of one
// line, role system, without its text.
// And it reads the first message of a session another session started in
// the Claude desktop app (its "Background (from the session that started
// this one)" block) as that session's message, without the shared notes
// folder line.
//
// The answers about cloud sessions are left out (claude_answers.go) without a
// new version, as only few conversations hold one and each would be built and
// uploaded again: one uploaded before stays until "cxt segments push" sends
// the session anew.
const ContentVersion = "content-4"
