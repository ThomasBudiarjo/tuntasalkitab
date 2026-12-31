package reading

import "testing"

func TestBooks(t *testing.T) {
	find := func(completed map[int]bool, name string) BookProgress {
		t.Helper()
		for _, b := range Books(completed) {
			if b.Name == name {
				return b
			}
		}
		t.Fatalf("no book %q", name)
		return BookProgress{}
	}

	all := make(map[int]bool)
	for day := 1; day <= 365; day++ {
		all[day] = true
	}
	read, total := 0, 0
	for _, b := range Books(all) {
		read += b.Read
		total += b.Total
	}
	if len(Books(all)) != 66 || read != 1189 || total != 1189 {
		t.Errorf("full plan: %d books, %d/%d chapters, want 66 and 1189/1189", len(Books(all)), read, total)
	}

	// Day 21 ends Kej. 27 and covers 28; day 20 holds the first part of 27.
	if got := find(map[int]bool{21: true}, "Kejadian"); got.Read != 1 || got.Total != 50 {
		t.Errorf("second half of a split chapter: %+v, want 1/50", got)
	}
	if got := find(map[int]bool{20: true, 21: true}, "Kejadian"); got.Read != 2 {
		t.Errorf("both halves: %+v, want 2 read", got)
	}
	if got := find(map[int]bool{206: true}, "Obaja"); got.Read != 1 || got.Total != 1 {
		t.Errorf("single-chapter book: %+v, want 1/1", got)
	}
}
