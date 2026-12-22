package main

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

func invalidRequestError(message string) error {
	return &pluginabi.Error{Code: pluginabi.ErrorCodeRequestScoped, Message: message, HTTPStatus: 400}
}

// prepareChatPayload rewrites the model to its bare upstream id and normalizes
// QwenCloud/DashScope thinking fields while preserving every unrelated JSON
// member verbatim. It returns the new payload and the bare upstream model.
func prepareChatPayload(payload []byte, requestedModel string, auth *authConfig, streamRequest bool) ([]byte, string, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(payload, &body); err != nil || body == nil {
		return nil, "", invalidRequestError("request body must be a JSON object")
	}

	bareModel := ""
	if raw, ok := body["model"]; ok {
		var m string
		if err := json.Unmarshal(raw, &m); err == nil {
			bareModel = stripNamespace(strings.TrimSpace(m))
		}
	}
	if bareModel == "" {
		bareModel = stripNamespace(strings.TrimSpace(requestedModel))
	}
	if bareModel == "" {
		return nil, "", invalidRequestError("request model is required")
	}
	modelRaw, _ := json.Marshal(bareModel)
	body["model"] = modelRaw

	streaming := streamRequest
	if raw, ok := body["stream"]; ok {
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			streaming = streaming || b
		}
	}
	if streaming {
		ensureStreamUsage(body)
	}

	normalizeThinkingFields(body, bareModel, auth.Thinking)

	out, err := json.Marshal(body)
	if err != nil {
		return nil, "", invalidRequestError("request body could not be encoded")
	}
	return out, bareModel, nil
}

func stripNamespace(model string) string {
	if rest, ok := strings.CutPrefix(model, modelNamespace+"/"); ok {
		if rest != "" && !strings.HasPrefix(rest, modelNamespace+"/") {
			return rest
		}
		return rest
	}
	return model
}

func ensureStreamUsage(body map[string]json.RawMessage) {
	raw, ok := body["stream_options"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		body["stream_options"] = json.RawMessage(`{"include_usage":true}`)
		return
	}
	var opts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &opts); err != nil || opts == nil {
		return
	}
	if _, exists := opts["include_usage"]; exists {
		return
	}
	opts["include_usage"] = json.RawMessage(`true`)
	if out, err := json.Marshal(opts); err == nil {
		body["stream_options"] = out
	}
}

func normalizeThinkingFields(body map[string]json.RawMessage, model string, defaults thinkingDefaults) {
	// Remember whether the client explicitly sent enable_thinking. A
	// configured default disable must never override an explicit request
	// effort or budget.
	_, explicitEnable := body["enable_thinking"]
	// Apply configured defaults only to absent fields.
	if defaults.EnableThinking != nil {
		if _, exists := body["enable_thinking"]; !exists {
			setJSONBool(body, "enable_thinking", *defaults.EnableThinking)
		}
	}
	if defaults.PreserveThinking != nil {
		if _, exists := body["preserve_thinking"]; !exists {
			setJSONBool(body, "preserve_thinking", *defaults.PreserveThinking)
		}
	}
	if defaults.ReasoningEffort != "" {
		if _, exists := body["reasoning_effort"]; !exists {
			raw, _ := json.Marshal(defaults.ReasoningEffort)
			body["reasoning_effort"] = raw
		}
	}
	if defaults.ThinkingBudget != nil {
		if _, exists := body["thinking_budget"]; !exists {
			raw, _ := json.Marshal(*defaults.ThinkingBudget)
			body["thinking_budget"] = raw
		}
	}

	thinkingOnly := thinkingOnlyModel(model)
	effort, effortExists, effortValid := jsonStringField(body, "reasoning_effort")
	budget, budgetExists, budgetValid := jsonIntField(body, "thinking_budget")
	enable, enableExists, enableValid := jsonBoolField(body, "enable_thinking")

	// Invalid/empty effort values are removed rather than forwarded blindly.
	if effortExists && !effortValid {
		delete(body, "reasoning_effort")
		effortExists = false
	}
	if budgetExists && (!budgetValid || budget <= 0) {
		delete(body, "thinking_budget")
		budgetExists = false
	}
	if enableExists && !enableValid {
		delete(body, "enable_thinking")
		enableExists = false
	}

	effort = strings.ToLower(strings.TrimSpace(effort))
	if effortExists && (effort == "" || effort == "auto") {
		delete(body, "reasoning_effort")
		effortExists = false
	}

	if thinkingOnly {
		// Thinking-only models must never receive an explicit disable.
		if enableExists && !enable {
			delete(body, "enable_thinking")
			enableExists = false
		}
		if effortExists && effort == "none" {
			delete(body, "reasoning_effort")
			effortExists = false
		}
	} else if enableExists && !enable {
		if !explicitEnable && (effortExists || budgetExists) {
			// The disable came only from plugin defaults. An explicit
			// request effort or budget takes precedence over that default.
			delete(body, "enable_thinking")
			enableExists = false
		} else {
			// Explicit disable wins over an injected/default effort or budget.
			delete(body, "reasoning_effort")
			delete(body, "thinking_budget")
			effortExists = false
			budgetExists = false
		}
	}

	if effortExists && effort == "none" {
		delete(body, "reasoning_effort")
		delete(body, "thinking_budget")
		setJSONBool(body, "enable_thinking", false)
		effortExists = false
		budgetExists = false
	}

	if effortExists {
		mapped := mapEffortForModel(model, effort)
		if mapped == "" {
			delete(body, "reasoning_effort")
		} else {
			raw, _ := json.Marshal(mapped)
			body["reasoning_effort"] = raw
		}
		// QwenCloud rejects reasoning_effort together with thinking_budget.
		delete(body, "thinking_budget")
		budgetExists = false
		if !thinkingOnly && !enableExists {
			setJSONBool(body, "enable_thinking", true)
			enableExists = true
		}
	} else if budgetExists {
		// thinking_budget implies thinking unless explicitly disabled above.
		if !thinkingOnly && !enableExists {
			setJSONBool(body, "enable_thinking", true)
			enableExists = true
		}
	}

	// Final conflict guard: never forward both controls.
	if _, hasEffort := body["reasoning_effort"]; hasEffort {
		delete(body, "thinking_budget")
	}
}

func setJSONBool(body map[string]json.RawMessage, key string, v bool) {
	if v {
		body[key] = json.RawMessage(`true`)
	} else {
		body[key] = json.RawMessage(`false`)
	}
}

func jsonStringField(body map[string]json.RawMessage, key string) (string, bool, bool) {
	raw, ok := body[key]
	if !ok {
		return "", false, false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", true, false
	}
	return s, true, true
}

func jsonBoolField(body map[string]json.RawMessage, key string) (bool, bool, bool) {
	raw, ok := body[key]
	if !ok {
		return false, false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, true, false
	}
	return b, true, true
}

func jsonIntField(body map[string]json.RawMessage, key string) (int64, bool, bool) {
	raw, ok := body[key]
	if !ok {
		return 0, false, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, true, false
	}
	n, ok := numberToInt64(v)
	if !ok {
		return 0, true, false
	}
	return n, true, true
}

func mapEffortForModel(model, effort string) string {
	l := strings.ToLower(strings.TrimSpace(model))
	effort = strings.ToLower(strings.TrimSpace(effort))
	if effort == "" || effort == "auto" {
		return ""
	}
	switch {
	case strings.HasPrefix(l, "qwen4-max"):
		switch effort {
		case "minimal", "low":
			return "low"
		case "medium", "high":
			return "high"
		case "xhigh", "max":
			return "xhigh"
		}
	case strings.HasPrefix(l, "qwen3.8-max"):
		switch effort {
		case "minimal", "low":
			return "low"
		case "medium":
			return "medium"
		case "high", "xhigh", "max":
			return "xhigh"
		}
	case strings.HasPrefix(l, "glm-5.4"):
		switch effort {
		case "minimal", "low":
			return "low"
		case "medium", "high":
			return "high"
		case "xhigh", "max":
			return "max"
		}
	}

	levels := []string{"low", "medium", "high"}
	if ts := thinkingForModel(model); ts != nil && len(ts.Levels) > 0 {
		levels = ts.Levels
	}
	if containsString(levels, effort) {
		return effort
	}
	switch effort {
	case "minimal":
		if containsString(levels, "low") {
			return "low"
		}
		return levels[0]
	case "max":
		if containsString(levels, "max") {
			return "max"
		}
		if containsString(levels, "xhigh") {
			return "xhigh"
		}
		if containsString(levels, "high") {
			return "high"
		}
		return levels[len(levels)-1]
	case "xhigh":
		if containsString(levels, "xhigh") {
			return "xhigh"
		}
		if containsString(levels, "high") {
			return "high"
		}
		return levels[len(levels)-1]
	case "high":
		if containsString(levels, "high") {
			return "high"
		}
		return levels[len(levels)-1]
	case "medium":
		if containsString(levels, "high") {
			return "high"
		}
		return levels[len(levels)-1]
	case "low":
		if containsString(levels, "low") {
			return "low"
		}
		return levels[0]
	default:
		return ""
	}
}

func rewriteResponseJSONChanged(data []byte) ([]byte, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return data, false
	}
	raw, ok := obj["model"]
	if !ok {
		return data, false
	}
	var model string
	if err := json.Unmarshal(raw, &model); err != nil || strings.TrimSpace(model) == "" {
		return data, false
	}
	if strings.HasPrefix(model, modelNamespace+"/") {
		return data, false
	}
	newModel, err := json.Marshal(modelNamespace + "/" + model)
	if err != nil {
		return data, false
	}
	obj["model"] = newModel
	out, err := json.Marshal(obj)
	if err != nil {
		return data, false
	}
	return out, true
}

func rewriteResponsePayload(payload []byte) []byte {
	out, changed := rewriteResponseJSONChanged(payload)
	if !changed {
		return payload
	}
	return out
}

// rewriteResponseStreamChunk works on either a bare JSON chunk (OpenAI chat
// clients) or already-framed SSE text (translator/native clients). It never
// adds a second SSE frame and never alters reasoning_content.
func rewriteResponseStreamChunk(chunk []byte) []byte {
	trimmed := bytes.TrimSpace(chunk)
	if len(trimmed) == 0 {
		return chunk
	}
	if trimmed[0] == '{' {
		if out, changed := rewriteResponseJSONChanged(trimmed); changed {
			return out
		}
		return chunk
	}
	lines := bytes.Split(chunk, []byte("\n"))
	changedAny := false
	for i, line := range lines {
		cr := false
		if len(line) > 0 && line[len(line)-1] == '\r' {
			cr = true
			line = line[:len(line)-1]
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		rest := line[len("data:"):]
		lead := 0
		for lead < len(rest) && rest[lead] == ' ' {
			lead++
		}
		payload := rest[lead:]
		if len(payload) == 0 || payload[0] != '{' {
			continue
		}
		out, changed := rewriteResponseJSONChanged(payload)
		if !changed {
			continue
		}
		rebuilt := make([]byte, 0, len("data:")+lead+len(out)+1)
		rebuilt = append(rebuilt, "data:"...)
		rebuilt = append(rebuilt, rest[:lead]...)
		rebuilt = append(rebuilt, out...)
		if cr {
			rebuilt = append(rebuilt, '\r')
		}
		lines[i] = rebuilt
		changedAny = true
	}
	if !changedAny {
		return chunk
	}
	return bytes.Join(lines, []byte("\n"))
}
