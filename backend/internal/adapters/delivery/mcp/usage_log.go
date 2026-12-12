package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
)

// The server writes one line to its standard log for each tool call, so that
// how the hosted server is used can be measured:
//
//	mcp_call tool=session_read ok=true ms=84 record_age_h=312 caller=3f9a1c0b7e21
//
// tool is one of the server's own tool names, or unknown; ok says whether the
// tool answered without error; ms is how long the call took; record_age_h is
// how many whole hours before the call the one record the call read was last
// written, left out when the call read no single record or its time is not
// known; caller is a pseudonym of the caller that changes every UTC day, left
// out unless UsageLogKeyEnv is set. Nothing a caller sends reaches the line:
// no account, name, address, token, argument or answer.

// UsageLogKeyEnv names the variable that holds the key of the caller
// pseudonym. Unset or empty, the line has no caller.
const UsageLogKeyEnv = "CXT_MCP_USAGE_LOG_KEY"

// usageLogKeyMinBytes is the shortest key the server accepts. A short key
// would let whoever reads the log try user IDs against the pseudonyms.
const usageLogKeyMinBytes = 32

// SetUsageLogKey sets the key of the caller pseudonym. An empty key leaves the
// caller out of the line; a key shorter than 32 bytes is refused, without
// saying what it was.
func (s *Server) SetUsageLogKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		s.usageKey = nil
		return nil
	}
	if len(key) < usageLogKeyMinBytes {
		return fmt.Errorf("%s must be at least %d characters long", UsageLogKeyEnv, usageLogKeyMinBytes)
	}
	s.usageKey = []byte(key)
	return nil
}

// usageToolName is the tool a call names when it is one of this server's
// tools, and unknown otherwise, so that no name a caller made up is logged.
func usageToolName(name string) string {
	switch name {
	case "repository_list", "session_list", "session_read", "session_commit", "session_summaries", "session_search":
		return name
	default:
		return "unknown"
	}
}

// usageRecord is filled by a tool while it answers: the time of the one record
// it read.
type usageRecord struct {
	at time.Time
}

type usageRecordKey struct{}

func withUsageRecord(ctx context.Context, record *usageRecord) context.Context {
	return context.WithValue(ctx, usageRecordKey{}, record)
}

// noteRecordTime notes a time of the record a tool call read. Of several, the
// newest is kept: when the record was last written.
func noteRecordTime(ctx context.Context, at *time.Time) {
	record, _ := ctx.Value(usageRecordKey{}).(*usageRecord)
	if record == nil || at == nil || at.IsZero() {
		return
	}
	if record.at.IsZero() || at.After(record.at) {
		record.at = *at
	}
}

// usageCaller is the first 12 hexadecimal digits of HMAC-SHA256 over the UTC
// date of the call and the caller's user ID: the same for one caller through a
// UTC day, and not to be turned back into the user ID without the key.
func usageCaller(key []byte, at time.Time, userID string) string {
	if len(key) == 0 || userID == "" {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(at.UTC().Format(time.DateOnly) + userID))
	return hex.EncodeToString(mac.Sum(nil))[:12]
}

// usageLine is the line logged for one tool call.
func usageLine(key []byte, tool string, ok bool, started, finished time.Time, record *usageRecord, userID string) string {
	var line strings.Builder
	line.WriteString("mcp_call tool=" + usageToolName(tool) + " ok=" + strconv.FormatBool(ok) +
		" ms=" + strconv.FormatInt(finished.Sub(started).Milliseconds(), 10))
	if record != nil && !record.at.IsZero() {
		// A record dated after the call (a computer's clock ahead) counts as new.
		hours := max(int64(started.Sub(record.at)/time.Hour), 0)
		line.WriteString(" record_age_h=" + strconv.FormatInt(hours, 10))
	}
	if caller := usageCaller(key, started, userID); caller != "" {
		line.WriteString(" caller=" + caller)
	}
	return line.String()
}

func (s *Server) usageNow() time.Time {
	if s.usageClock != nil {
		return s.usageClock()
	}
	return time.Now()
}

func (s *Server) logUsage(line string) {
	if s.usageLog != nil {
		s.usageLog.Print(line)
		return
	}
	log.Print(line)
}
