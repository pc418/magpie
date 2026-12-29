package gateway

import (
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/jsonread"
	"github.com/yetone/magpie/internal/provider"
)

// The ChatGPT backend generates fields in schema order. Both withFields
// (even just to turn streaming on) and codexBody sort object members.
// Remember the order before either, not the values: a masked description,
// a renamed tool or a field dropped on retry must never come back.
type codexOrderKey struct{}

type codexOrder struct {
	text, tools, choice fieldOrder
	history             []fieldOrder
	none                bool
}

func withCodexOrder(r *http.Request, body []byte) *http.Request {
	if !provider.CodexAgentPrompt(r.Context()) {
		return r
	}
	var o codexOrder
	text := topView(body, "text")
	o.text = readFieldOrder(text)
	o.none = topView(body, "reasoning").Get("effort").Str == "none"
	o.tools = readFieldOrder(topView(body, "tools"))
	o.choice = readFieldOrder(topView(body, "tool_choice"))
	o.history = codexHistoryOrder(body)
	if !o.none && len(o.text)+len(o.tools)+len(o.choice)+len(o.history) == 0 && topView(body, "previous_response_id").Str == "" {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), codexOrderKey{}, &o))
}

func codexHistoryOrder(body []byte) []fieldOrder {
	var history []fieldOrder
	if bodyHas(body, `"additional_tools"`) || bodyHas(body, `"tool_search_output"`) {
		codexHistoryTools(body, func(v gjson.Result) { history = append(history, readFieldOrder(v)) })
	}
	return history
}

// previousResponse has prepended the stored items. Read the combined
// tool lists in their new positions before serve rewrites the input.
func withCodexReplayOrder(r *http.Request, body []byte) *http.Request {
	o, _ := r.Context().Value(codexOrderKey{}).(*codexOrder)
	if o == nil {
		return r
	}
	replay := *o
	replay.history = codexHistoryOrder(body)
	return r.WithContext(context.WithValue(r.Context(), codexOrderKey{}, &replay))
}

// Tool lists in the history can move when leading instructions are lifted.
func codexHistoryTools(body []byte, visit func(gjson.Result)) {
	topView(body, "input").ForEach(func(_, item gjson.Result) bool {
		switch item.Get("type").Str {
		case "additional_tools", "tool_search_output":
			if tools := item.Get("tools"); tools.IsArray() {
				visit(tools)
			}
		}
		return true
	})
}

func codexOrderFor(ctx context.Context, p provider.Provider, proto provider.Protocol) *codexOrder {
	if proto != provider.Responses || accountAgent(p) != "codex" || p.IsPlugin() {
		return nil
	}
	o, _ := ctx.Value(codexOrderKey{}).(*codexOrder)
	return o
}

// An agent may ask for no reasoning even where the account's picker
// starts at low. Let the backend decide, and keep the normal retry and
// memory of a refusal.
func (o *codexOrder) asksNone() bool { return o != nil && o.none }

// Without a level list, a refusal of the agent's none says nothing
// about minimal or about requests using Codex's normal fitting.
func codexNoneRefused(model string) string { return "agent prompt none\x00" + model }

func (s *Server) codexNoneEffort(p provider.Provider, model string) string {
	if !s.fits(p.ID, codexNoneRefused(model), provider.Responses) || s.turnedAway(p, model, "none", provider.Responses) {
		return onEffort(p, model)
	}
	return "none"
}

// A refusal can also come without a list of levels, or in a stream
// gathered for a non-streaming client. Don't retry unrelated errors.
func refusedNone(h *holdWriter) bool {
	if !badRequest(h.code()) && h.code() != http.StatusBadGateway {
		return false
	}
	body := h.errBody()
	if code := namedStatusOf(body); code != 0 && !badRequest(code) {
		return false
	}
	_, refused := effortRefused(body, "none")
	return refused
}

func (o *codexOrder) onWire(ctx context.Context, body []byte) []byte {
	// A refusal may have brought reasoning back on. The held stream's
	// retry and the request log both need the level actually sent.
	if o.asksNone() {
		if at, _ := ctx.Value(wireAtKey{}).(*wireAt); at != nil {
			at.effort, at.set = bodyEffort(provider.Responses, body), true
		}
	}
	return o.apply(body)
}

// apply restores the order before the body goes on the wire, and before a refused
// schema is put in words instead. Only values in the outgoing body count.
func (o *codexOrder) apply(body []byte) []byte {
	if o == nil {
		return body
	}
	var edits []rawEdit
	put := func(raw gjson.Result, order fieldOrder) {
		if len(order) == 0 || raw.Index <= 0 {
			return
		}
		var v any
		if decodeNumbers([]byte(raw.Raw), &v) != nil {
			return
		}
		out := order.appendTo(make([]byte, 0, len(raw.Raw)), v)
		if string(out) != raw.Raw {
			edits = append(edits, rawEdit{raw.Index, raw.Index + len(raw.Raw), raw.Raw, string(out)})
		}
	}
	if len(o.text) > 0 {
		put(topView(body, "text"), o.text)
	}
	if len(o.tools) > 0 {
		put(topView(body, "tools"), o.tools)
	}
	if len(o.choice) > 0 {
		put(topView(body, "tool_choice"), o.choice)
	}
	if len(o.history) > 0 {
		i := 0
		codexHistoryTools(body, func(v gjson.Result) {
			if i < len(o.history) {
				put(v, o.history[i])
				i++
			}
		})
	}
	return editedBody(body, edits)
}

// fieldOrder gives each object's keys and the order inside each member or
// array element. No string values or references to the request survive.
type fieldOrder []orderedField

type orderedField struct {
	name  string
	child fieldOrder
}

func readFieldOrder(v gjson.Result) fieldOrder {
	if !v.IsObject() && !v.IsArray() {
		return nil
	}
	r := jsonread.Reader{B: []byte(v.Raw)}
	var o fieldOrder
	if !o.read(&r, 0) {
		return nil
	}
	return o
}

func (o *fieldOrder) read(r *jsonread.Reader, depth int) bool {
	if depth > jsonread.MaxDepth {
		return false
	}
	add := func(name []byte) bool {
		*o = append(*o, orderedField{name: jsonread.Text(name)})
		return (*o)[len(*o)-1].child.read(r, depth+1)
	}
	switch r.Peek() {
	case '{':
		return r.Object(add)
	case '[':
		// Enum and required lists need no per-element storage.
		i := 0
		return r.Array(func() bool {
			i++
			if c := r.Peek(); c != '{' && c != '[' {
				return r.Skip()
			}
			for len(*o) < i {
				*o = append(*o, orderedField{})
			}
			return (*o)[i-1].child.read(r, depth+1)
		})
	}
	return r.Skip()
}

func (o fieldOrder) appendTo(dst []byte, value any) []byte {
	switch v := value.(type) {
	case map[string]any:
		dst = append(dst, '{')
		start := len(dst)
		put := func(k string, children fieldOrder) {
			x, ok := v[k]
			if !ok {
				return
			}
			if len(dst) > start {
				dst = append(dst, ',')
			}
			dst = children.appendTo(append(appendJSONString(dst, k), ':'), x)
			delete(v, k)
		}
		for _, f := range o {
			key := f.name
			if _, ok := v[key]; !ok && key == "oneOf" {
				key = "anyOf" // codexToolStrict
			}
			put(key, f.child)
		}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			put(k, nil)
		}
		return append(dst, '}')
	case []any:
		dst = append(dst, '[')
		for i, x := range v {
			if i > 0 {
				dst = append(dst, ',')
			}
			var child fieldOrder
			if i < len(o) {
				child = o[i].child
			}
			dst = child.appendTo(dst, x)
		}
		return append(dst, ']')
	}
	dst, _ = appendJSONValue(dst, value) // scalars from decodeNumbers
	return dst
}
