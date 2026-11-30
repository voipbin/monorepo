// Package hookpath holds the helpers for the path of a received hook request.
//
// The path of a KakaoTalk counseling-talk hook carries the webhook secret after the account id, so the path
// must be cut before it is written to a log.
package hookpath

import "strings"

const (
	// accountPrefixSegments is the number of the path segments up to and including the account id of
	// "/v1.0/conversation/accounts/<account_id>": the empty segment before the first slash, v1.0, conversation, accounts, <account_id>.
	accountPrefixSegments = 5

	kakaotalkSegment = "cstalk"
)

// Redact returns the path for logging: the query is dropped, and everything after the account id of a conversation
// account hook path (the webhook secret) is cut. The "conversation/accounts" pair is searched anywhere in the path,
// so a path with an extra or a missing slash is cut the same way.
func Redact(path string) string {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}

	segments := strings.Split(path, "/")
	for i := 0; i+2 < len(segments); i++ {
		if strings.EqualFold(segments[i], "conversation") && strings.EqualFold(segments[i+1], "accounts") {
			return strings.Join(segments[:i+3], "/")
		}
	}

	// A path that does not match the route (a misspelled url registered at the provider) is not routed, but it
	// is still logged by the access log, so the secret segment in front of the counseling talk segment is cut.
	for i := 2; i < len(segments); i++ {
		if strings.EqualFold(segments[i], kakaotalkSegment) {
			return strings.Join(segments[:i-1], "/")
		}
	}

	return path
}

// IsKakaoTalk returns true when the decoded path of a conversation account hook has the counseling-talk
// segment after the account id. The match is segment-wise and case sensitive, and empty segments are ignored.
// The same rule is implemented in conversation-manager (conversationhandler isKakaoTalkPath). Change both together.
func IsKakaoTalk(path string) bool {
	segments := strings.Split(path, "/")
	if len(segments) <= accountPrefixSegments || segments[2] != "conversation" || segments[3] != "accounts" {
		return false
	}

	for _, s := range segments[accountPrefixSegments:] {
		if s == kakaotalkSegment {
			return true
		}
	}

	return false
}
