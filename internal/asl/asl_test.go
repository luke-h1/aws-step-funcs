package asl_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/luke-h1/aws-step-funcs/internal/approval"
	"github.com/luke-h1/aws-step-funcs/internal/asl"
	"github.com/luke-h1/aws-step-funcs/internal/fraud"
	"github.com/luke-h1/aws-step-funcs/internal/imports"
	"github.com/luke-h1/aws-step-funcs/internal/inventory"
	"github.com/luke-h1/aws-step-funcs/internal/order"
	"github.com/luke-h1/aws-step-funcs/internal/payment"
	"github.com/luke-h1/aws-step-funcs/internal/sfnerr"
	"github.com/luke-h1/aws-step-funcs/internal/shipping"
	"github.com/luke-h1/aws-step-funcs/internal/validate"
)

type contract struct {
	in, out reflect.Type
}

var functions = map[string]contract{
	"fn_validate_order":    {reflect.TypeFor[order.SagaInput](), reflect.TypeFor[validate.Output]()},
	"fn_fraud_check":       {reflect.TypeFor[order.SagaInput](), reflect.TypeFor[fraud.Output]()},
	"fn_inventory_reserve": {reflect.TypeFor[inventory.ReserveInput](), reflect.TypeFor[inventory.ReserveOutput]()},
	"fn_inventory_release": {reflect.TypeFor[inventory.ReleaseInput](), reflect.TypeFor[inventory.ReleaseOutput]()},
	"fn_payment_charge":    {reflect.TypeFor[payment.ChargeInput](), reflect.TypeFor[payment.ChargeOutput]()},
	"fn_payment_refund":    {reflect.TypeFor[payment.RefundInput](), reflect.TypeFor[payment.RefundOutput]()},
	"fn_payment_settle":    {reflect.TypeFor[payment.SettleInput](), reflect.TypeFor[payment.SettleOutput]()},
	"fn_request_approval":  {reflect.TypeFor[approval.RequestInput](), reflect.TypeFor[approval.RequestOutput]()},
	"fn_ship_order":        {reflect.TypeFor[shipping.Input](), reflect.TypeFor[shipping.Output]()},
	"fn_import_batch":      {reflect.TypeFor[imports.BatchInput](), reflect.TypeFor[imports.BatchOutput]()},
	"fn_import_summary":    {reflect.TypeFor[imports.SummaryInput](), reflect.TypeFor[imports.Summary]()},
}

var builtinErrorPrefixes = []string{"States.", "Lambda.", "DynamoDB.", "StepFunctions."}

func loadAll(t *testing.T) map[string][]asl.Scope {
	t.Helper()
	fsys := os.DirFS("../../statemachines")
	paths, err := fs.Glob(fsys, "*.asl.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no state machines found: %v", err)
	}
	out := map[string][]asl.Scope{}
	for _, p := range paths {
		def, err := asl.Load(fsys, p)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(p), ".asl.json")
		out[name] = asl.Scopes(name, def)
	}
	return out
}

func TestGraphIsWired(t *testing.T) {
	for _, scopes := range loadAll(t) {
		for _, s := range scopes {
			if _, ok := s.States[s.StartAt]; !ok {
				t.Errorf("%s: StartAt %q is not a state", s.Path, s.StartAt)
			}
			reached := map[string]bool{}
			queue := []string{s.StartAt}
			for len(queue) > 0 {
				name := queue[0]
				queue = queue[1:]
				if reached[name] {
					continue
				}
				reached[name] = true
				state, ok := s.States[name]
				if !ok {
					t.Errorf("%s: transition to missing state %q", s.Path, name)
					continue
				}
				queue = append(queue, asl.Targets(state)...)
				terminal := slices.Contains([]any{"Choice", "Succeed", "Fail"}, state["Type"]) || state["End"] == true
				if !terminal && state["Next"] == nil {
					t.Errorf("%s/%s: needs Next or End", s.Path, name)
				}
			}
			for name := range s.States {
				if !reached[name] {
					t.Errorf("%s/%s: unreachable", s.Path, name)
				}
			}
		}
	}
}

func TestErrorNamesMatchGo(t *testing.T) {
	used := map[string]bool{}
	for _, scopes := range loadAll(t) {
		for _, s := range scopes {
			for name, state := range s.States {
				for _, e := range asl.ErrorNames(state) {
					used[e] = true
					builtin := slices.ContainsFunc(builtinErrorPrefixes, func(p string) bool { return strings.HasPrefix(e, p) })
					if !builtin && !slices.Contains(sfnerr.All, sfnerr.Name(e)) {
						t.Errorf("%s/%s: error %q is not in sfnerr.All, so nothing can raise it", s.Path, name, e)
					}
				}
			}
		}
	}
	for _, name := range sfnerr.All {
		if !used[string(name)] {
			t.Errorf("sfnerr.%s is never matched by a Retry, Catch or Choice", name)
		}
	}
}

func TestLambdaPayloadsMatchGoTypes(t *testing.T) {
	seen := map[string]bool{}
	for _, scopes := range loadAll(t) {
		for _, s := range scopes {
			for _, inv := range asl.Invocations(s) {
				where := s.Path + "/" + inv.State
				c, ok := functions[inv.Placeholder]
				if !ok {
					t.Errorf("%s: no Go contract for %s", where, inv.Placeholder)
					continue
				}
				seen[inv.Placeholder] = true
				want := jsonFields(c.in)
				got := slices.Sorted(slices.Values(inv.PayloadKeys))
				if !slices.Equal(got, want) {
					t.Errorf("%s: Payload keys %v, Go %s expects %v", where, got, c.in, want)
				}
				outFields := jsonFields(c.out)
				for _, ref := range inv.ResultRefs {
					if !slices.Contains(outFields, ref) {
						t.Errorf("%s: reads $.Payload.%s, but %s has no such field (States.Runtime at run time)", where, ref, c.out)
					}
				}
			}
		}
	}
	for fn := range functions {
		if !seen[fn] {
			t.Errorf("%s has a Go contract but no state invokes it", fn)
		}
	}
}

func jsonFields(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
