package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// A schema is part of the prompt: the model writes its fields in order.
// Check what reaches the account, after the model, tier, stream and tool
// rewrites as well as the ChatGPT body shaper.
func TestCodexOwnPromptStructuredOrder(t *testing.T) {
	const pair = `{"type":"object","properties":{"source":{"type":"string"},"gloss":{"type":"string"}},"required":["source","gloss"],"additionalProperties":false}`
	const schema = `{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"rows":{"type":"array","items":` + pair + `},"count":{"type":"integer"}},"required":["rows","count"],"additionalProperties":false}`
	const turn = `{"model":"codex/gpt-5.6-luna","input":[{"role":"system","content":[{"type":"input_text","text":"example","prompt_cache_breakpoint":{"mode":"explicit"}}]},{"role":"user","content":"word"}],"reasoning":{"effort":"none"},"store":false,"max_output_tokens":1024,"text":{"format":{"type":"json_schema","name":"result","strict":true,"schema":` + schema + `}},"prompt_cache_key":"example-key","prompt_cache_options":{"mode":"explicit","ttl":"30m"}`
	f := orderedChatGPT(t)
	for _, extra := range []string{`}`, `,"stream":true,"service_tier":"fast","tools":[{"type":"function","name":"lookup","parameters":` + pair + `}]}`} {
		code, body := postOwn(t, "/v1/responses", turn+extra)
		if code != 200 {
			t.Fatalf("reply: %d %s", code, body)
		}
		text := topGet(f.got, "text")
		if text.Get("format.schema").Raw != schema || !text.Get("format.strict").Bool() {
			t.Errorf("format: %s", text.Raw)
		}
		if topGet(f.got, "instructions").String() != "example" || len(topGet(f.got, "input").Array()) != 1 || topGet(f.got, "prompt_cache_key").String() != "example-key" {
			t.Errorf("prompt: %s", f.got)
		}
		if got := topGet(f.got, "reasoning"); got.Get("effort").String() != "none" || got.Get("summary").Exists() {
			t.Errorf("reasoning: %s", got.Raw)
		}
		if strings.Contains(extra, "tools") {
			if tool := topGet(f.got, "tools").Get("0"); tool.Get("parameters").Raw != pair || tool.Get("strict").Raw != "false" || topGet(f.got, "service_tier").String() != "priority" {
				t.Errorf("tool or tier: %s", f.got)
			}
		}
	}
}

func orderedChatGPT(t *testing.T) *fake {
	t.Helper()
	f := &fake{t: t, reply: piReply}
	ownPromptChatGPT(t, f)
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{{ID: "gpt-5.6-luna", Efforts: []string{"low", "medium", "high", "xhigh", "max"}}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCodexOwnPromptNoneRefused(t *testing.T) {
	const turn = `{"model":"codex/gpt-5.6-luna","input":"word","reasoning":{"effort":"none"},"text":{"format":{"type":"json_schema","name":"item","strict":true,"schema":{"type":"object","properties":{"z":{"type":"number"},"a":{"type":"string"}},"required":["z","a"],"additionalProperties":false}}}`
	const refusal = `{"message":"Unsupported value: 'none' is not supported with this model. Supported values are: 'low', 'medium', 'high'.","param":"reasoning.effort","type":"invalid_request_error","code":400}`
	for _, tc := range []struct {
		name, tail string
		event      bool
	}{
		{"HTTP", `}`, false}, {"stream", `,"stream":true}`, true}, {"gather", `}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := orderedChatGPT(t)
			f.refuse = func(b []byte) (int, string) {
				if !strings.HasPrefix(topGet(b, "text").Get("format.schema.properties").Raw, `{"z":`) {
					t.Errorf("schema reordered: %s", b)
				}
				if bodyEffort(provider.Responses, b) == "none" {
					if !tc.event {
						return http.StatusBadRequest, `{"error":` + refusal + `}`
					}
					f.reply = sse(`data: {"type":"response.failed","response":{"status":"failed","error":` + refusal + `}}`)
				} else {
					f.reply = piReply
				}
				return 0, ""
			}
			srv := New()
			for i, want := range []int{2, 1} {
				f.calls = 0
				code, body := postTo(t, srv, "/v1/responses", turn+tc.tail)
				if code != 200 || !strings.Contains(body, "a cat") || f.calls != want || bodyEffort(provider.Responses, f.got) != "low" {
					t.Fatalf("turn %d: %d %s after %d calls, last %s", i+1, code, body, f.calls, f.got)
				}
				if tries := lastRoute(srv).Tries; len(tries) == 0 || tries[len(tries)-1].Effort != "low" {
					t.Fatalf("tries: %+v", tries)
				}
			}
		})
	}
}

func TestCodexOwnPromptOrderOnlyForOtherClients(t *testing.T) {
	const turn = `{"model":"codex/gpt-5.6-luna","input":"word","reasoning":{"effort":"none"},"text":{"format":{"type":"json_schema","name":"item","schema":{"type":"object","properties":{"z":{"type":"number"},"a":{"type":"string"}}}}}}`
	f := orderedChatGPT(t)
	for _, ua := range []string{"codex_cli_rs/0.170.0", "other"} {
		if ua == "other" {
			if err := settings.Save(settings.Settings{}); err != nil {
				t.Fatal(err)
			}
		}
		code, body := postOwn(t, "/v1/responses", turn, "User-Agent", ua)
		if code != 200 || bodyEffort(provider.Responses, f.got) != "low" || !strings.HasPrefix(topGet(f.got, "text").Get("format.schema.properties").Raw, `{"a":`) {
			t.Fatalf("%s: %d %s; upstream: %s", ua, code, body, f.got)
		}
	}
}

func TestCodexOwnPromptConcurrentRefusals(t *testing.T) {
	const turn = `{"model":"codex/gpt-5.6-luna","input":"word","reasoning":{"effort":"none"},"stream":true,"store":false}`
	refusal := sse(`data: {"type":"response.failed","response":{"status":"failed","error":{"message":"Unsupported value: 'none' is not supported with this model. Supported values are: 'low', 'medium', 'high'.","param":"reasoning.effort","type":"invalid_request_error","code":400}}}`)
	ownPromptChatGPT(t, &fake{t: t})
	first, release := make(chan struct{}), make(chan struct{})
	up := newPrevUp(t, func(n int, b []byte) (int, string, string) {
		if n == 1 {
			close(first)
			<-release // let the other caller learn the refusal first
		}
		if bodyEffort(provider.Responses, b) == "none" {
			return 200, "text/event-stream", refusal
		}
		return 200, "text/event-stream", piReply
	})
	provider.CodexBase = up.srv.URL + "/backend-api/codex"
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{{ID: "gpt-5.6-luna", Efforts: []string{"low", "medium", "high"}}}); err != nil {
		t.Fatal(err)
	}
	srv := New()
	ask := func() {
		if code, body := postTo(t, srv, "/v1/responses", turn); code != 200 || !strings.Contains(body, "a cat") {
			t.Errorf("reply: %d %s", code, body)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ask()
	}()
	select {
	case <-first:
		ask()
	case <-done:
		t.Error("first request never reached upstream")
	}
	close(release)
	<-done
	ask()
	up.mu.Lock()
	defer up.mu.Unlock()
	var levels []string
	for _, b := range up.got {
		levels = append(levels, bodyEffort(provider.Responses, b))
	}
	if strings.Join(levels, ",") != "none,none,low,low,low" {
		t.Fatalf("attempts: %v", levels)
	}
}

func TestCodexOwnPromptVerbosityRefused(t *testing.T) {
	const turn = `{"model":"codex/gpt-5.6-luna","input":"word","reasoning":{"effort":"none"},"text":{"format":{"type":"json_schema","name":"item","strict":true,"schema":{"type":"object","properties":{},"additionalProperties":false}}`
	f := orderedChatGPT(t)
	f.refuse = func(b []byte) (int, string) {
		if topGet(b, "text").Get("verbosity").Str == "high" {
			return http.StatusBadRequest, `{"error":{"message":"Unsupported value: 'high' is not supported with this model. Supported values are: 'low', 'medium'.","param":"text.verbosity","type":"invalid_request_error","code":"unsupported_value"}}`
		}
		return 0, ""
	}
	srv := New()
	code, body := postTo(t, srv, "/v1/responses", turn+`,"verbosity":"high"}}`)
	if code != 400 || !strings.Contains(body, "text.verbosity") || f.calls != 1 {
		t.Errorf("verbosity refusal: %d %s after %d attempts", code, body, f.calls)
	}
	f.calls = 0
	code, body = postTo(t, srv, "/v1/responses", turn+`}}`)
	if code != 200 || !strings.Contains(body, "a cat") || f.calls != 1 || bodyEffort(provider.Responses, f.got) != "none" {
		t.Fatalf("next request: %d %s after %d attempts; upstream: %s", code, body, f.calls, f.got)
	}
}

func TestCodexOwnPromptRefusalStaysLocal(t *testing.T) {
	const turn = `{"model":"codex/gpt-5.6-luna","input":"word","reasoning":{"effort":"none"}}`
	f := &fake{t: t, reply: piReply}
	ownPromptChatGPT(t, f)
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{{ID: "gpt-5.6-luna", Efforts: []string{"minimal", "low", "medium"}}}); err != nil {
		t.Fatal(err)
	}
	f.refuse = func(b []byte) (int, string) {
		if bodyEffort(provider.Responses, b) == "none" {
			return http.StatusBadRequest, `{"error":{"message":"Unsupported value: 'none' is not supported with this model.","param":"reasoning.effort","type":"invalid_request_error","code":"unsupported_value"}}`
		}
		return 0, ""
	}
	srv := New()
	for _, attempts := range []int{2, 1} {
		f.calls = 0
		code, body := postTo(t, srv, "/v1/responses", turn)
		if code != 200 || !strings.Contains(body, "a cat") || f.calls != attempts || bodyEffort(provider.Responses, f.got) != "low" {
			t.Fatalf("fallback: %d %s after %d attempts; upstream: %s", code, body, f.calls, f.got)
		}
	}
	for _, ua := range []string{"codex_cli_rs/0.170.0", "other"} {
		if ua == "other" {
			if err := settings.Save(settings.Settings{}); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(strings.Replace(turn, "none", "minimal", 1)))
		req.Header.Set("User-Agent", ua)
		rec := httptest.NewRecorder()
		f.calls = 0
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 || f.calls != 1 || bodyEffort(provider.Responses, f.got) != "minimal" {
			t.Errorf("%s: %d after %d attempts; upstream: %s", ua, rec.Code, f.calls, f.got)
		}
	}
}

func TestCodexOwnPromptPreviousToolOrder(t *testing.T) {
	f := orderedChatGPT(t)
	old := prevResponses
	prevResponses = newPrevStore(prevCap, prevTTL)
	t.Cleanup(func() { prevResponses = old })
	srv := New()
	const first = `{"z":{"type":"number"},"a":{"type":"number"}}`
	const second = `{"y":{"type":"string"},"b":{"type":"string"}}`
	ask := func(prev, name, properties string) string {
		turn := `{"model":"codex/gpt-5.6-luna","text":{"format":{"type":"json_schema","name":"item","strict":true,"schema":{"type":"object","properties":{},"additionalProperties":false}}},"input":[`
		if properties != "" {
			turn += `{"type":"additional_tools","tools":[{"type":"function","name":"` + name + `","parameters":{"type":"object","properties":` + properties + `}}]},`
		}
		turn += `{"role":"user","content":"word"}]`
		if prev != "" {
			turn += `,"previous_response_id":"` + prev + `"`
		}
		return responseID(t, askResponses(t, srv, "", turn+`}`))
	}
	id := ask("", "earlier", first)
	if !strings.Contains(topGet(f.got, "input").Raw, first) {
		t.Fatalf("first request: %s", f.got)
	}
	check := func(stage string) {
		t.Helper()
		input := topGet(f.got, "input").Raw
		if !strings.Contains(input, first) || !strings.Contains(input, second) {
			t.Errorf("replay %s: %s", stage, input)
		}
	}
	id = ask(id, "later", second)
	check("with new tools")
	ask(id, "", "")
	check("without new tools")
}
