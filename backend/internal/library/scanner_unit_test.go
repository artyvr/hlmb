package library

import "testing"

func TestRootWorkerCountBudget(t *testing.T) {
	cases := []struct {
		workers, roots, want int
	}{
		{1, 1, 1},
		{4, 1, 4},
		{4, 4, 1},
		{8, 4, 2},
		{5, 4, 1},
		{3, 4, 1},
		{0, 4, 1},
		{4, 0, 4},
	}
	for _, tc := range cases {
		got := rootWorkerCount(tc.workers, tc.roots)
		if got != tc.want {
			t.Errorf("rootWorkerCount(%d, %d) = %d, want %d", tc.workers, tc.roots, got, tc.want)
		}
		parallel := minInt(maxInt(tc.workers, 1), tc.roots)
		if tc.roots > 0 && got*parallel > maxInt(tc.workers, 1) {
			t.Errorf("worker budget exceeded: %d workers/root * %d parallel roots > %d", got, parallel, tc.workers)
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
