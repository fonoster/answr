package lang

// ratio says how alike two words are, from 0 to 1: 2*M/T, where M is the size of the matching blocks and T the length of
// both. It is SequenceMatcher.ratio of Python's difflib, whose order matters: the longest block first, then what is left
// on each side of it. An edit distance picks other names.
func ratio(a, b string) float64 {
	x, y := []rune(a), []rune(b)
	if len(x)+len(y) == 0 {
		return 1
	}
	return 2 * float64(matching(x, y)) / float64(len(x)+len(y))
}

func matching(a, b []rune) int {
	size, fromA, fromB := 0, 0, 0
	ends := make([]int, len(b)+1) // ends[j+1] is the length of the block that ends at the current rune of a and at b[j]
	for i := range a {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] != b[j] {
				ends[j+1] = 0
				continue
			}
			ends[j+1] = ends[j] + 1
			// Of blocks as long, the first in a wins, then the first in b.
			from := j + 1 - ends[j+1]
			if n := ends[j+1]; n > size || n == size && i+1-n == fromA && from < fromB {
				size, fromA, fromB = n, i+1-n, from
			}
		}
	}
	if size == 0 {
		return 0
	}
	return size + matching(a[:fromA], b[:fromB]) + matching(a[fromA+size:], b[fromB+size:])
}

// distance is the letters to add, drop or change to make a of b.
func distance(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := range x {
		corner := row[0]
		row[0] = i + 1
		for j := range y {
			change := corner
			if x[i] != y[j] {
				change++
			}
			corner = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(y)]
}
