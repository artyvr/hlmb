package catalog

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func BenchmarkPureEscapeLikePattern(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = escapeLikePattern("Midnight 100%_Blue\\test")
	}
}

func BenchmarkPureCursorEncodeDecode(b *testing.B) {
	b.ReportAllocs()
	tm := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	id := uuid.New()
	c := encodeCursor(tm, id)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c2 := encodeCursor(tm, id)
		if _, _, err := decodeCursor(c2); err != nil {
			b.Fatal(err)
		}
		_ = c
	}
}
