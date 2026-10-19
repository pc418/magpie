package gateway

import (
	"net/http"
	"testing"
)

// A ChatGPT socket kept for a conversation is reused only by a turn signed
// as the client its handshake named: with Settings' "ChatGPT: agent's own
// prompt" turned between two turns, the next one opens its own socket under
// its own name rather than going on the old one (own/codex-own-prompt.md).
func TestCodexKeptSocketKeyedByItsClient(t *testing.T) {
	turn := func(originator, ua, version string) *http.Request {
		req, err := http.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer t")
		req.Header.Set("Chatgpt-Account-Id", "acct")
		req.Header.Set("Session-Id", "s1")
		req.Header.Set("Originator", originator)
		req.Header.Set("User-Agent", ua)
		if version != "" {
			req.Header.Set("Version", version)
		}
		return req
	}
	codex := codexKeepKey(turn("codex_cli_rs", "codex_cli_rs/0.163.0", "0.163.0"), nil)
	if codex == "" {
		t.Fatal("no key")
	}
	if again := codexKeepKey(turn("codex_cli_rs", "codex_cli_rs/0.163.0", "0.163.0"), nil); again != codex {
		t.Fatal("the same client's next turn has another key")
	}
	if magpie := codexKeepKey(turn("magpie", "magpie/v0.1.5793 (darwin; arm64)", ""), nil); magpie == codex {
		t.Fatal("a turn under magpie's name takes the socket Codex CLI's handshake opened")
	}
}
