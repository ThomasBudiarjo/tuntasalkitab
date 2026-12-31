package reading

import (
	"strconv"
	"strings"
)

// bookOrder lists all 66 books in canonical order.
var bookOrder = strings.Split("Kejadian|Keluaran|Imamat|Bilangan|Ulangan|Yosua|Hakim-hakim|Rut|"+
	"1 Samuel|2 Samuel|1 Raja-raja|2 Raja-raja|1 Tawarikh|2 Tawarikh|Ezra|Nehemia|Ester|"+
	"Ayub|Mazmur|Amsal|Pengkhotbah|Kidung Agung|Yesaya|Yeremia|Ratapan|Yehezkiel|Daniel|"+
	"Hosea|Yoel|Amos|Obaja|Yunus|Mikha|Nahum|Habakuk|Zefanya|Hagai|Zakharia|Maleakhi|"+
	"Matius|Markus|Lukas|Yohanes|Kisah Para Rasul|Roma|1 Korintus|2 Korintus|Galatia|Efesus|"+
	"Filipi|Kolose|1 Tesalonika|2 Tesalonika|1 Timotius|2 Timotius|Titus|Filemon|Ibrani|"+
	"Yakobus|1 Petrus|2 Petrus|1 Yohanes|2 Yohanes|3 Yohanes|Yudas|Wahyu", "|")

// BookProgress is how many chapters of a book are read in full.
type BookProgress struct {
	Name  string `json:"name"`
	Read  int    `json:"read"`
	Total int    `json:"total"`
}

// Books returns the progress of all 66 books in canonical order. The plan
// splits long chapters over several days; such a chapter counts once every day
// that covers part of it is completed.
func Books(completed map[int]bool) []BookProgress {
	chapters := make(map[string]map[int]bool, len(bookOrder))
	for day := 1; day <= 365; day++ {
		for _, part := range strings.Split(GetPassageByDayOfYear(day), "; ") {
			book, first, last := chapterRange(part)
			if chapters[book] == nil {
				chapters[book] = make(map[int]bool)
			}
			for c := first; c <= last; c++ {
				read, seen := chapters[book][c]
				chapters[book][c] = completed[day] && (read || !seen)
			}
		}
	}
	books := make([]BookProgress, len(bookOrder))
	for i, name := range bookOrder {
		books[i] = BookProgress{Name: name, Total: len(chapters[name])}
		for _, read := range chapters[name] {
			if read {
				books[i].Read++
			}
		}
	}
	return books
}

// chapterRange splits a plan reference such as "Kej. 27:46-28:22" into its book
// and the first and last chapter it touches.
func chapterRange(passage string) (book string, first, last int) {
	full := addDefaultChapter(expandAbbreviation(strings.TrimSpace(passage)))
	space := strings.LastIndex(full, " ")
	from, to, isRange := strings.Cut(full[space+1:], "-")
	fromChapter, _, fromVerse := strings.Cut(from, ":")
	first, _ = strconv.Atoi(fromChapter)
	last = first
	if toChapter, _, toVerse := strings.Cut(to, ":"); isRange && (toVerse || !fromVerse) {
		last, _ = strconv.Atoi(toChapter)
	}
	return full[:space], first, last
}
