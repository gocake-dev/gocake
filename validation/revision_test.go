package validation

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestReviewEmptyAndRuleDefaults(t *testing.T) {
	for _, tc := range []struct {
		when    When
		allowed bool
	}{{Always, true}, {Never, false}, {OnCreate, false}, {OnUpdate, true}} {
		v := NewValidator().NotEmptyString("f", On(tc.when))
		if got := len(v.Validate(map[string]any{"f": ""}, true)) == 0; got != tc.allowed {
			t.Errorf("empty allowed = %v, want %v", got, tc.allowed)
		}
	}
	for _, value := range []any{[]string{}, map[string]string{}} {
		v := NewValidator().NotEmptyArray("f")
		if len(v.Validate(map[string]any{"f": value}, true)) != 1 {
			t.Errorf("typed empty %T passed", value)
		}
	}
	v := NewValidator().NotEmptyArray("f").AllowEmptyFor("f", nil, Always, "")
	if len(v.Validate(map[string]any{"f": []string{}}, true)) != 0 {
		t.Fatal("nil flags did not preserve EmptyArray")
	}
	fail := Rule{Func: func(any, *Context) (bool, string) { return false, "" }}
	v = NewValidator().SetStopOnFailure(true).Add("f", "a", fail.WithLast(false)).Add("f", "b", fail)
	if got := len(v.Validate(map[string]any{"f": "x"}, true)["f"]); got != 2 {
		t.Fatalf("explicit Last(false) stopped at %d", got)
	}
	v = NewValidator().SetStopOnFailure(true).Integer("f", Last(false), Message("")).Numeric("f")
	errs := v.Validate(map[string]any{"f": "bad"}, true)["f"]
	if len(errs) != 2 || errs[0].Message != defaultInvalidMessage || v.Field("f").Rule("integer").Kind != "isInteger" {
		t.Fatalf("helper defaults: %+v", errs)
	}
}

func TestReviewExactBoundsAndNullEquality(t *testing.T) {
	const n = int64(9007199254740993)
	for _, v := range []*Validator{
		NewValidator().GreaterThan("f", n), NewValidator().LessThan("f", n),
		NewValidator().GreaterThanOrEqual("f", n+1), NewValidator().LessThanOrEqual("f", n-1),
	} {
		if len(v.Validate(map[string]any{"f": n}, true)) == 0 {
			t.Fatal("integer bound lost precision")
		}
	}
	if Comparison(nil, CompareEqual, "0") || !Comparison(nil, CompareEqual, "") || !IsInteger("10\n") {
		t.Fatal("PHP 8 null/integer semantics")
	}
	first := decimalPattern(2)
	second := decimalPattern(2)
	if first != second || !Decimal("1.20\n", 2) {
		t.Fatal("decimal pattern not cached or newline rejected")
	}
}

func TestReviewNestedNumericStringKeys(t *testing.T) {
	var indexes []any
	child := NewValidator().Add("x", "record", Rule{Func: func(_ any, ctx *Context) (bool, string) {
		indexes = append(indexes, ctx.NestedManyIndex)
		return false, "bad"
	}})
	v := NewValidator().AddNestedMany("items", child)
	errs := v.Validate(map[string]any{"items": map[string]any{"10": map[string]any{"x": 1}, "2": map[string]any{"x": 1}}}, true)
	if !reflect.DeepEqual(indexes, []any{2, 10}) {
		t.Fatalf("indexes: %#v", indexes)
	}
	if got := errs["items"][0].Rule; got != "2" {
		t.Fatalf("first index: %s", got)
	}
}

func TestReviewUploadOptionsAtConstruction(t *testing.T) {
	for _, options := range []UploadOptions{{MinSize: "bad size"}, {MaxSize: struct{}{}}, {Types: "image/png"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("invalid options accepted: %+v", options)
				}
			}()
			NewValidator().UploadedFile("f", options)
		}()
	}
}

type reviewDNS struct {
	mxErr, ipErr error
	seen         []string
	deadline     time.Time
}

func (r *reviewDNS) LookupMX(ctx context.Context, host string) ([]*net.MX, error) {
	r.seen = append(r.seen, host)
	r.deadline, _ = ctx.Deadline()
	return nil, r.mxErr
}
func (r *reviewDNS) LookupIP(_ context.Context, _, host string) ([]net.IP, error) {
	r.seen = append(r.seen, host)
	return []net.IP{net.IPv4(192, 0, 2, 1)}, r.ipErr
}

func TestReviewEmailDNSFailuresAndAbsoluteName(t *testing.T) {
	missing := &net.DNSError{IsNotFound: true}
	resolver := &reviewDNS{mxErr: missing}
	before := time.Now()
	valid, err := EmailDeepResult(t.Context(), "a@example.com", resolver)
	if err != nil || !valid || !reflect.DeepEqual(resolver.seen, []string{"example.com.", "example.com."}) || resolver.deadline.IsZero() || resolver.deadline.Sub(before) > EmailLookupTimeout+time.Second {
		t.Fatalf("DNS: %v %v %+v", valid, err, resolver)
	}
	failed := errors.New("resolver unavailable")
	for _, r := range []*reviewDNS{{mxErr: failed}, {mxErr: missing, ipErr: failed}} {
		if valid, err := EmailDeepResult(t.Context(), "a@example.com", r); valid || !errors.Is(err, failed) {
			t.Fatalf("failure hidden: %v %v", valid, err)
		}
	}
}
