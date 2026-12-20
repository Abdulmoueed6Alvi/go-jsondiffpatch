package jsondiffpatch

import (
	"math"
	"sort"
)

// lcs is jsondiffpatch's longest common subsequence (same tie breaking): the
// matched indices in a1 and a2.
func lcs(a1, a2 []any, mc *matchContext) ([]int, []int) {
	len1, len2 := len(a1), len(a2)
	matrix := make([][]int, len1+1)
	for i := range matrix {
		matrix[i] = make([]int, len2+1)
	}
	for x := 1; x <= len1; x++ {
		row, before := matrix[x], matrix[x-1]
		for y := 1; y <= len2; y++ {
			if matchItems(a1, a2, x-1, y-1, mc) {
				row[y] = before[y-1] + 1
			} else if before[y] > row[y-1] {
				row[y] = before[y]
			} else {
				row[y] = row[y-1]
			}
		}
	}
	var idx1, idx2 []int
	i1, i2 := len1, len2
	for i1 != 0 && i2 != 0 {
		switch {
		case matchItems(a1, a2, i1-1, i2-1, mc):
			idx1 = append(idx1, i1-1)
			idx2 = append(idx2, i2-1)
			i1--
			i2--
		case matrix[i1][i2-1] > matrix[i1-1][i2]:
			i2--
		default:
			i1--
		}
	}
	for l, r := 0, len(idx1)-1; l < r; l, r = l+1, r-1 {
		idx1[l], idx1[r] = idx1[r], idx1[l]
		idx2[l], idx2[r] = idx2[r], idx2[l]
	}
	return idx1, idx2
}

func sortInts(s []int) { sort.Ints(s) }

func sortIndexed(s []indexed) {
	sort.SliceStable(s, func(i, j int) bool { return s[i].index < s[j].index })
}

// truthy is JavaScript's Boolean(v).
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case missingT:
		return false
	}
	if f, ok := number(v); ok {
		return f != 0 && !math.IsNaN(f)
	}
	return true
}
