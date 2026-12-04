package execname_test

import (
	"strings"
	"testing"

	"github.com/luke-h1/aws-step-funcs/internal/execname"
)

func TestFromID(t *testing.T) {
	tests := []struct {
		id      string
		wantErr bool
	}{
		{id: "ord_123-abc"},
		{id: "", wantErr: true},
		{id: "has space", wantErr: true},
		{id: "ord/1", wantErr: true},
		{id: "ünïcode", wantErr: true},
		{id: strings.Repeat("a", execname.MaxIDLen)},
		{id: strings.Repeat("a", execname.MaxIDLen+1), wantErr: true},
	}
	for _, tt := range tests {
		_, err := execname.FromID(tt.id)
		if (err != nil) != tt.wantErr {
			t.Errorf("FromID(%q) err = %v, wantErr %v", tt.id, err, tt.wantErr)
		}
	}
}

func TestFromContentIsStableAndShort(t *testing.T) {
	a := execname.FromContent("import", []byte("a,b\n1,2\n"))
	b := execname.FromContent("import", []byte("a,b\n1,2\n"))
	if a != b {
		t.Fatalf("names differ for equal content: %q vs %q", a, b)
	}
	if len(a) > 80 {
		t.Fatalf("name length %d exceeds 80", len(a))
	}
}
