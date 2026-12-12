package mcp

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/wnsdy95/cxthub/backend/internal/domain"
)

func supportedProtocol(value string) bool {
	switch value {
	case "2024-11-05", "2025-03-26", latestProtocol:
		return true
	default:
		return false
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) mcpMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	if !s.validMCPOrigin(w, r) {
		return
	}
	w.Header().Set("Allow", "POST")
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "stateless MCP endpoint accepts POST only"})
}

func (s *Server) mcpPost(w http.ResponseWriter, r *http.Request) {
	if !s.validMCPOrigin(w, r) {
		return
	}
	user, err := s.requestUser(r, false)
	if err != nil {
		s.mcpUnauthorized(w)
		return
	}
	r = r.WithContext(s.withCredential(r.Context(), bearerToken(r)))
	if !acceptsMediaType(r.Header.Get("Accept"), "application/json") ||
		!acceptsMediaType(r.Header.Get("Accept"), "text/event-stream") {
		writeJSON(w, http.StatusNotAcceptable, map[string]any{
			"jsonrpc": "2.0", "error": rpcError{Code: -32600, Message: "Accept must include application/json and text/event-stream"}, "id": nil,
		})
		return
	}
	if !hasMediaType(r, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{
			"jsonrpc": "2.0", "error": rpcError{Code: -32600, Message: "Content-Type application/json required"}, "id": nil,
		})
		return
	}
	var req rpcRequest
	if err := decodeSingleJSON(w, r, 1<<20, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"jsonrpc": "2.0", "error": rpcError{Code: -32600, Message: "invalid JSON-RPC request"}, "id": nil,
		})
		return
	}
	if req.Method != "initialize" {
		protocol := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
		if protocol == "" {
			protocol = "2025-03-26"
		}
		if !supportedProtocol(protocol) {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"jsonrpc": "2.0", "error": rpcError{Code: -32600, Message: "unsupported MCP-Protocol-Version"}, "id": requestID(req.ID),
			})
			return
		}
	}
	result, rpcErr := s.dispatch(r, user, req)
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	response := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID)}
	if rpcErr != nil {
		response["error"] = rpcErr
	} else {
		response["result"] = result
	}
	writeJSON(w, http.StatusOK, response)
}

func requestID(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

func acceptsMediaType(header, target string) bool {
	for _, item := range strings.Split(header, ",") {
		mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(item))
		if err != nil || !strings.EqualFold(mediaType, target) {
			continue
		}
		if q, ok := params["q"]; ok {
			quality, err := strconv.ParseFloat(q, 64)
			if err != nil || quality <= 0 {
				continue
			}
		}
		return true
	}
	return false
}

// MCP clients such as Codex and Claude normally make server-to-server requests
// and omit Origin. If a browser-originated request does include Origin, require
// an exact match with CXT_PUBLIC_URL so the HTTP transport cannot be reached by
// an unrelated website through DNS rebinding or ambient browser credentials.
func (s *Server) validMCPOrigin(w http.ResponseWriter, r *http.Request) bool {
	raw := strings.TrimSpace(r.Header.Get("Origin"))
	if raw == "" {
		return true
	}
	origin, err := url.Parse(raw)
	public, publicErr := url.Parse(s.publicURL)
	valid := err == nil && publicErr == nil && origin.User == nil && origin.RawQuery == "" && origin.Fragment == "" &&
		(origin.Path == "" || origin.Path == "/") && strings.EqualFold(origin.Scheme, public.Scheme) && strings.EqualFold(origin.Host, public.Host)
	if !valid {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"jsonrpc": "2.0", "error": rpcError{Code: -32000, Message: "Origin is not allowed"}, "id": nil,
		})
		return false
	}
	return true
}

func (s *Server) dispatch(r *http.Request, user domain.User, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		protocol := latestProtocol
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		if supportedProtocol(params.ProtocolVersion) {
			protocol = params.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "cxthub-cloud", "version": "1"},
			"instructions":    serverInstructions,
		}, nil
	case "notifications/initialized", "notifications/cancelled":
		return nil, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": toolDefinitions()}, nil
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil || call.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "invalid tool call parameters"}
		}
		// One line per call measures use; see usage_log.go for what it holds
		// and what it never does.
		record := &usageRecord{}
		started := s.usageNow()
		text, err := s.runTool(withUsageRecord(r.Context(), record), user, call.Name, call.Arguments)
		s.logUsage(usageLine(s.usageKey, call.Name, err == nil, started, s.usageNow(), record, user.ID))
		if err != nil {
			if errors.Is(err, domain.ErrBreakGlassAuditUnavailable) {
				return toolText("Error: "+domain.ErrBreakGlassAuditUnavailable.Error(), true), nil
			}
			return toolText("Error: "+err.Error(), true), nil
		}
		return toolText(text, false), nil
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
}

func toolText(text string, isError bool) map[string]any {
	result := map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}
	if isError {
		result["isError"] = true
	}
	return result
}

func schema(properties map[string]any, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func readAnnotations() map[string]any {
	return map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
}

func repositoryProperty() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "Repository as namespace/repository/repository, its CXTHub URL, or an exact repo ID. Call repository_list first when unknown.",
	}
}

func toolDefinitions() []map[string]any {
	defs := []map[string]any{
		{
			"name": "repository_list", "description": "List a bounded page of CXTHub repositories whose sessions the signed-in user may read.",
			"annotations": readAnnotations(), "inputSchema": schema(map[string]any{
				"query": map[string]any{"type": "string", "maxLength": 128, "description": "Optional case-insensitive repository path filter."},
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Maximum rows; default 50."},
			}),
		},
	}
	defs = append(defs, sessionToolDefinitions()...)
	for _, def := range defs {
		props := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
		props["cursor"] = map[string]any{"type": "string", "maxLength": 4096, "description": "Continuation from next_cursor. Keep repository and selection/filter arguments unchanged."}
	}
	return defs
}
