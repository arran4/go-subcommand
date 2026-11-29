package interactive

import (
	"bytes"
	"testing"
)

func TestDemo(t *testing.T) {
	var out bytes.Buffer
	if err := Demo(&out); err != nil {
		t.Fatal(err)
	}
	const want = "embedded:list session=initial all=true\n" +
		"embedded:list session=work all=false\n" +
		"external decision: application history screen (HistoryScreen)\n"
	if got := out.String(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
