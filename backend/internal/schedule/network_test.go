package schedule

import (
	"slices"
	"testing"
)

func TestParseLinks(t *testing.T) {
	got, problem := parseLinks("3, 5ss + 2;1FF-4 days,2FS", 5, 6)
	want := []link{{2, "FS", 0}, {4, "SS", 2}, {0, "FF", -4}, {1, "FS", 0}}
	if problem != "" || !slices.Equal(got, want) {
		t.Fatalf("got %v %q", got, problem)
	}
	var text []string
	for _, l := range got {
		text = append(text, l.String())
	}
	if !slices.Equal(text, []string{"3", "5SS+2", "1FF-4", "2"}) {
		t.Errorf("text = %v", text)
	}
	for _, bad := range []string{"x", "0", "7", "6", "1,1", "2FS+", "3 4", "1FS+9999"} {
		if _, problem := parseLinks(bad, 5, 6); problem == "" {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestCriticalPath(t *testing.T) {
	// 0 ─FS→ 1 ─FS→ 3 เป็นสายวิกฤต ส่วน 2 มีเวลาเผื่อ 2 วัน และ 4 เริ่มพร้อม 1 แต่จบก่อน
	spans := []span{{0, 5}, {5, 10}, {5, 8}, {10, 12}, {5, 7}}
	links := [][]link{nil, {{0, "FS", 0}}, {{0, "FS", 0}}, {{1, "FS", 0}, {2, "FS", 0}}, {{1, "SS", 0}}}
	got, ok := criticalPath(spans, links)
	if !ok || !slices.Equal(got, []bool{true, true, false, true, false}) {
		t.Fatalf("critical = %v, ok = %v", got, ok)
	}
	links[0] = []link{{3, "FS", 0}}
	if _, ok := criticalPath(spans, links); ok {
		t.Error("cycle must be detected")
	}

	for kind, want := range map[string]int{"FS": 12, "SS": 7, "FF": 8, "SF": 3} { // งานก่อนหน้า 5-10 เว้น 2 วัน งานนี้ยาว 4 วัน
		l := link{kind: kind, lag: 2}
		if got := l.earliest(span{5, 10}, 4); got != want {
			t.Errorf("%s earliest = %d, want %d", kind, got, want)
		}
		if got := l.latestEnd(span{want, want + 4}, 5); got != 10 {
			t.Errorf("%s latest end = %d, want 10", kind, got)
		}
	}
}
