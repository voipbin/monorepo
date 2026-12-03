package providerhelperhandler

import (
	"encoding/json"
	"errors"
	"strings"

	"monorepo/bin-ai-manager/models/providerhelper"
)

var errUnparsable = errors.New("providerhelper: no usable response object")

// rawAnswer is the model answer before the checks. Suggestions are decoded one by one so that a malformed
// item (for example a list where a string is expected) drops only itself.
type rawAnswer struct {
	Message     string            `json:"message"`
	Suggestions []json.RawMessage `json:"suggestions"`
}

// parseAnswer extracts the JSON object of the model answer. It accepts the bare object or an object inside
// other text (the first "{" to the last "}"). The error carries no model text.
func parseAnswer(content string) (*providerhelper.InterpretResponse, error) {
	content = strings.TrimSpace(content)

	var raw rawAnswer
	if err := json.Unmarshal([]byte(content), &raw); err != nil {
		start, end := strings.Index(content, "{"), strings.LastIndex(content, "}")
		if start < 0 || end <= start {
			return nil, errUnparsable
		}
		raw = rawAnswer{}
		if err2 := json.Unmarshal([]byte(content[start:end+1]), &raw); err2 != nil {
			return nil, errUnparsable
		}
	}

	res := &providerhelper.InterpretResponse{Message: raw.Message}
	for _, item := range raw.Suggestions {
		var s providerhelper.Suggestion
		if err := json.Unmarshal(item, &s); err != nil {
			continue
		}
		res.Suggestions = append(res.Suggestions, s)
	}
	return res, nil
}
