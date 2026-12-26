package content

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseM3UAndLRC(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	body := "#EXTM3U\n#EXTINF:100,Artist - Song\n/api/v1/tracks/" + a.String() + "/stream\n" +
		"#EXTINF:90,Artist - Two\nhttp://localhost/api/v1/stream/" + b.String() + "\n" +
		"/api/v1/tracks/" + a.String() + "/stream\nnot-a-track\n"
	ids, err := ParseM3U(body)
	if err != nil || len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Fatalf("ParseM3U = %v, %v", ids, err)
	}
	lines := ParseLRC("[00:01.50][00:02]Hello World\n[00:03.123]Next")
	if len(lines) != 3 || lines[0].TimeMS != 1500 || lines[0].Text != "Hello World" || lines[1].TimeMS != 2000 || lines[1].Text != "Hello World" || lines[2].TimeMS != 3123 || lines[2].Text != "Next" {
		t.Fatalf("ParseLRC = %+v", lines)
	}
	if len(strings.TrimSpace("")) != 0 {
		t.Fatal("unreachable")
	}
}
