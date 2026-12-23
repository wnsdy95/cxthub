package sessionrecords

import (
	"encoding/json"
	"io"
	"path/filepath"

	"github.com/wnsdy95/cxthub-cli/internal/adapters/providerfs"
	"github.com/wnsdy95/cxthub-cli/internal/domain"
)

// codexHeadLimit bounds the first line of a session file, which holds the
// session's instructions too.
const codexHeadLimit = 4 << 20

// CodexWithoutPerson reports whether the session file under sessions says
// that nobody sits at the session: `codex exec`, a session another program
// runs through MCP, or an agent another agent started. Checked with Codex
// 0.180.0, which writes the file before it runs the first hook. A file that is
// not there or says nothing is no such session.
func CodexWithoutPerson(sessions, id string) bool {
	if !domain.ValidSessionID(id) {
		return false
	}
	paths, err := filepath.Glob(filepath.Join(sessions, "*", "*", "*", "rollout-*-"+id+".jsonl"))
	if err != nil || len(paths) == 0 {
		return false
	}
	file, err := providerfs.OpenRegularFile(paths[0])
	if err != nil {
		return false
	}
	defer file.Close()
	var head struct {
		Type    string `json:"type"`
		Payload struct {
			Source any `json:"source"`
		} `json:"payload"`
	}
	if json.NewDecoder(io.LimitReader(file, codexHeadLimit)).Decode(&head) != nil || head.Type != "session_meta" {
		return false
	}
	switch source := head.Payload.Source.(type) {
	case string:
		return source == "exec" || source == "mcp"
	case map[string]any:
		return true
	}
	return false
}
