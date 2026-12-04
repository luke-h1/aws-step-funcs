package asl

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
)

// The .asl.json files are Terraform templates. A numeric placeholder such as
// "TimeoutSeconds": ${approval_timeout_seconds} is not valid JSON until
// templatefile renders it, so Load swaps each one for a number first.
var unquotedPlaceholder = regexp.MustCompile(`:\s*\$\{\w+\}`)

type Definition = map[string]any

func Load(fsys fs.FS, path string) (Definition, error) {
	raw, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}
	var def Definition
	if err := json.Unmarshal(unquotedPlaceholder.ReplaceAll(raw, []byte(": 1")), &def); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return def, nil
}

type Scope struct {
	Path    string
	StartAt string
	States  map[string]Definition
}

// Scopes returns the top-level state list and every nested Parallel branch and
// Map item processor. Next targets resolve only inside their own scope.
func Scopes(path string, def Definition) []Scope {
	s := Scope{Path: path, StartAt: str(def["StartAt"]), States: map[string]Definition{}}
	scopes := []Scope{s}
	states, _ := def["States"].(map[string]any)
	for name, raw := range states {
		state, _ := raw.(map[string]any)
		s.States[name] = state
		for i, b := range list(state["Branches"]) {
			if branch, ok := b.(map[string]any); ok {
				scopes = append(scopes, Scopes(fmt.Sprintf("%s/%s[%d]", path, name, i), branch)...)
			}
		}
		for _, key := range []string{"ItemProcessor", "Iterator"} {
			if proc, ok := state[key].(map[string]any); ok {
				scopes = append(scopes, Scopes(path+"/"+name, proc)...)
			}
		}
	}
	return scopes
}

func Targets(state Definition) []string {
	var out []string
	for _, key := range []string{"Next", "Default"} {
		if t := str(state[key]); t != "" {
			out = append(out, t)
		}
	}
	for _, key := range []string{"Choices", "Catch"} {
		for _, raw := range list(state[key]) {
			if m, ok := raw.(map[string]any); ok && str(m["Next"]) != "" {
				out = append(out, str(m["Next"]))
			}
		}
	}
	return out
}

func ErrorNames(state Definition) []string {
	var out []string
	for _, key := range []string{"Retry", "Catch"} {
		for _, raw := range list(state[key]) {
			m, _ := raw.(map[string]any)
			for _, name := range list(m["ErrorEquals"]) {
				out = append(out, str(name))
			}
		}
	}
	for _, raw := range list(state["Choices"]) {
		m, _ := raw.(map[string]any)
		for _, rule := range append([]any{m}, list(m["Or"])...) {
			r, _ := rule.(map[string]any)
			if str(r["Variable"]) == "$.error.Error" {
				out = append(out, str(r["StringEquals"]))
			}
		}
	}
	return out
}

type Invocation struct {
	State       string
	Placeholder string
	PayloadKeys []string
	ResultRefs  []string
}

var (
	placeholder = regexp.MustCompile(`^\$\{(\w+)\}$`)
	payloadRef  = regexp.MustCompile(`(?:^\$|\$states\.result)\.Payload\.(\w+)`)
)

func Invocations(scope Scope) []Invocation {
	var out []Invocation
	for name, state := range scope.States {
		args, ok := state["Parameters"].(map[string]any)
		if !ok {
			args, ok = state["Arguments"].(map[string]any)
		}
		if !ok {
			continue
		}
		m := placeholder.FindStringSubmatch(str(args["FunctionName"]))
		if m == nil {
			continue
		}
		inv := Invocation{State: name, Placeholder: m[1]}
		payload, _ := args["Payload"].(map[string]any)
		for key := range payload {
			inv.PayloadKeys = append(inv.PayloadKeys, trimPathSuffix(key))
		}
		for _, key := range []string{"ResultSelector", "Assign"} {
			sel, _ := state[key].(map[string]any)
			for _, v := range sel {
				for _, ref := range payloadRef.FindAllStringSubmatch(str(v), -1) {
					inv.ResultRefs = append(inv.ResultRefs, ref[1])
				}
			}
		}
		out = append(out, inv)
	}
	return out
}

func trimPathSuffix(key string) string {
	if len(key) > 2 && key[len(key)-2:] == ".$" {
		return key[:len(key)-2]
	}
	return key
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}
