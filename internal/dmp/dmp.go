// Copyright 2018 The diff-match-patch Authors (https://github.com/google/diff-match-patch).
// Ported to Go, on UTF-16 code units, by Abdul Moueed Alvi, 2026.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may not
// use this file except in compliance with the License. You may obtain a copy
// of the License at http://www.apache.org/licenses/LICENSE-2.0 (also in the
// LICENSE file of this directory). Unless required by applicable law or agreed
// to in writing, software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express
// or implied. See the License for the specific language governing permissions
// and limitations under the License.

// Package dmp is a port of diff-match-patch as jsondiffpatch uses it
// (@dmsnell/diff-match-patch 1.1.0, the JavaScript version), working on UTF-16
// code units so that offsets, splits and the patch text are the same as in
// JavaScript.
package dmp

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// Op is the kind of a Diff.
type Op int8

const (
	// Delete marks text only in the first string.
	Delete Op = -1
	// Insert marks text only in the second string.
	Insert Op = 1
	// Equal marks text in both.
	Equal Op = 0
)

// Diff is one piece of a diff.
type Diff struct {
	Op   Op
	Text []uint16
}

// Patch is one hunk of a patch.
type Patch struct {
	Diffs            []Diff
	Start1, Start2   int
	Length1, Length2 int
}

// DMP holds the settings, with the JavaScript defaults from New.
type DMP struct {
	DiffTimeout          time.Duration
	DiffEditCost         int
	MatchThreshold       float64
	MatchDistance        int
	PatchDeleteThreshold float64
	PatchMargin          int
	MatchMaxBits         int
}

// New returns the defaults of diff_match_patch().
func New() *DMP {
	return &DMP{
		DiffTimeout:          time.Second,
		DiffEditCost:         4,
		MatchThreshold:       0.5,
		MatchDistance:        1000,
		PatchDeleteThreshold: 0.5,
		PatchMargin:          4,
		MatchMaxBits:         32,
	}
}

// ---------------------------------------------------------------- strings

// sub is JavaScript's String.prototype.substring.
func sub(s []uint16, start, end int) []uint16 {
	n := len(s)
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	if start > n {
		start = n
	}
	if end > n {
		end = n
	}
	if start > end {
		start, end = end, start
	}
	return s[start:end:end]
}

func from(s []uint16, start int) []uint16 { return sub(s, start, len(s)) }

func eq(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cat(parts ...[]uint16) []uint16 {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]uint16, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// indexOf is String.prototype.indexOf(pattern, from).
func indexOf(s, pattern []uint16, start int) int {
	if start < 0 {
		start = 0
	}
	if start > len(s) {
		start = len(s)
	}
	if len(pattern) == 0 {
		return start
	}
outer:
	for i := start; i+len(pattern) <= len(s); i++ {
		for j := range pattern {
			if s[i+j] != pattern[j] {
				continue outer
			}
		}
		return i
	}
	return -1
}

// lastIndexOf is String.prototype.lastIndexOf(pattern, from).
func lastIndexOf(s, pattern []uint16, start int) int {
	if start < 0 {
		start = 0
	}
	if start > len(s)-len(pattern) {
		start = len(s) - len(pattern)
	}
outer:
	for i := start; i >= 0; i-- {
		for j := range pattern {
			if s[i+j] != pattern[j] {
				continue outer
			}
		}
		return i
	}
	return -1
}

func isHigh(c uint16) bool { return c >= 0xD800 && c <= 0xDBFF }
func isLow(c uint16) bool  { return c >= 0xDC00 && c <= 0xDFFF }

// ---------------------------------------------------------------- diff

// DiffMain is diff_main(text1, text2, checklines).
func (d *DMP) DiffMain(text1, text2 []uint16, checklines bool) []Diff {
	deadline := time.Time{}
	if d.DiffTimeout > 0 {
		deadline = time.Now().Add(d.DiffTimeout)
	}
	return d.diffMain(text1, text2, checklines, deadline)
}

func (d *DMP) diffMain(text1, text2 []uint16, checklines bool, deadline time.Time) []Diff {
	if eq(text1, text2) {
		if len(text1) > 0 {
			return []Diff{{Equal, text1}}
		}
		return []Diff{}
	}
	n := commonPrefix(text1, text2)
	prefix := text1[:n:n]
	text1 = text1[n:]
	text2 = text2[n:]
	n = commonSuffix(text1, text2)
	suffix := text1[len(text1)-n:]
	text1 = text1[: len(text1)-n : len(text1)-n]
	text2 = text2[: len(text2)-n : len(text2)-n]
	diffs := d.compute(text1, text2, checklines, deadline)
	if len(prefix) > 0 {
		diffs = append([]Diff{{Equal, prefix}}, diffs...)
	}
	if len(suffix) > 0 {
		diffs = append(diffs, Diff{Equal, suffix})
	}
	return d.cleanupMerge(diffs)
}

func (d *DMP) compute(text1, text2 []uint16, checklines bool, deadline time.Time) []Diff {
	if len(text1) == 0 {
		return []Diff{{Insert, text2}}
	}
	if len(text2) == 0 {
		return []Diff{{Delete, text1}}
	}
	long, short := text1, text2
	if len(text1) <= len(text2) {
		long, short = text2, text1
	}
	if i := indexOf(long, short, 0); i != -1 {
		op := Insert
		if len(text1) > len(text2) {
			op = Delete
		}
		return []Diff{{op, sub(long, 0, i)}, {Equal, short}, {op, from(long, i+len(short))}}
	}
	if len(short) == 1 {
		return []Diff{{Delete, text1}, {Insert, text2}}
	}
	if hm := d.halfMatch(text1, text2); hm != nil {
		a := d.diffMain(hm[0], hm[2], checklines, deadline)
		b := d.diffMain(hm[1], hm[3], checklines, deadline)
		out := append(a, Diff{Equal, hm[4]})
		return append(out, b...)
	}
	if checklines && len(text1) > 100 && len(text2) > 100 {
		return d.lineMode(text1, text2, deadline)
	}
	return d.bisect(text1, text2, deadline)
}

func (d *DMP) lineMode(text1, text2 []uint16, deadline time.Time) []Diff {
	chars1, chars2, lines := linesToChars(text1, text2)
	diffs := d.diffMain(chars1, chars2, false, deadline)
	charsToLines(diffs, lines)
	diffs = d.CleanupSemantic(diffs)
	diffs = append(diffs, Diff{Equal, nil})
	pointer, countDelete, countInsert := 0, 0, 0
	var textDelete, textInsert []uint16
	for pointer < len(diffs) {
		switch diffs[pointer].Op {
		case Insert:
			countInsert++
			textInsert = cat(textInsert, diffs[pointer].Text)
		case Delete:
			countDelete++
			textDelete = cat(textDelete, diffs[pointer].Text)
		case Equal:
			if countDelete >= 1 && countInsert >= 1 {
				start := pointer - countDelete - countInsert
				diffs = splice(diffs, start, countDelete+countInsert)
				pointer = start
				subDiff := d.diffMain(textDelete, textInsert, false, deadline)
				diffs = splice(diffs, pointer, 0, subDiff...)
				pointer += len(subDiff)
			}
			countInsert, countDelete = 0, 0
			textDelete, textInsert = nil, nil
		}
		pointer++
	}
	return diffs[:len(diffs)-1]
}

// splice is Array.prototype.splice: removes n items at i and inserts items.
func splice(diffs []Diff, i, n int, items ...Diff) []Diff {
	out := make([]Diff, 0, len(diffs)-n+len(items))
	out = append(out, diffs[:i]...)
	out = append(out, items...)
	return append(out, diffs[i+n:]...)
}

func (d *DMP) bisect(text1, text2 []uint16, deadline time.Time) []Diff {
	len1, len2 := len(text1), len(text2)
	maxD := (len1 + len2 + 1) / 2
	vOffset := maxD
	vLength := 2 * maxD
	v1 := make([]int, vLength)
	v2 := make([]int, vLength)
	for i := range v1 {
		v1[i] = -1
		v2[i] = -1
	}
	v1[vOffset+1] = 0
	v2[vOffset+1] = 0
	delta := len1 - len2
	front := delta%2 != 0
	k1start, k1end, k2start, k2end := 0, 0, 0, 0
	for dd := 0; dd < maxD; dd++ {
		if !deadline.IsZero() && time.Now().After(deadline) {
			break
		}
		for k1 := -dd + k1start; k1 <= dd-k1end; k1 += 2 {
			k1Offset := vOffset + k1
			var x1 int
			if k1 == -dd || (k1 != dd && v1[k1Offset-1] < v1[k1Offset+1]) {
				x1 = v1[k1Offset+1]
			} else {
				x1 = v1[k1Offset-1] + 1
			}
			y1 := x1 - k1
			for x1 < len1 && y1 < len2 && text1[x1] == text2[y1] {
				x1++
				y1++
			}
			v1[k1Offset] = x1
			if x1 > len1 {
				k1end += 2
			} else if y1 > len2 {
				k1start += 2
			} else if front {
				k2Offset := vOffset + delta - k1
				if k2Offset >= 0 && k2Offset < vLength && v2[k2Offset] != -1 {
					x2 := len1 - v2[k2Offset]
					if x1 >= x2 {
						return d.bisectSplit(text1, text2, x1, y1, deadline)
					}
				}
			}
		}
		for k2 := -dd + k2start; k2 <= dd-k2end; k2 += 2 {
			k2Offset := vOffset + k2
			var x2 int
			if k2 == -dd || (k2 != dd && v2[k2Offset-1] < v2[k2Offset+1]) {
				x2 = v2[k2Offset+1]
			} else {
				x2 = v2[k2Offset-1] + 1
			}
			y2 := x2 - k2
			for x2 < len1 && y2 < len2 && text1[len1-x2-1] == text2[len2-y2-1] {
				x2++
				y2++
			}
			v2[k2Offset] = x2
			if x2 > len1 {
				k2end += 2
			} else if y2 > len2 {
				k2start += 2
			} else if !front {
				k1Offset := vOffset + delta - k2
				if k1Offset >= 0 && k1Offset < vLength && v1[k1Offset] != -1 {
					x1 := v1[k1Offset]
					y1 := vOffset + x1 - k1Offset
					x2 = len1 - x2
					if x1 >= x2 {
						return d.bisectSplit(text1, text2, x1, y1, deadline)
					}
				}
			}
		}
	}
	return []Diff{{Delete, text1}, {Insert, text2}}
}

func (d *DMP) bisectSplit(text1, text2 []uint16, x, y int, deadline time.Time) []Diff {
	a := d.diffMain(sub(text1, 0, x), sub(text2, 0, y), false, deadline)
	b := d.diffMain(from(text1, x), from(text2, y), false, deadline)
	return append(a, b...)
}

func linesToChars(text1, text2 []uint16) ([]uint16, []uint16, [][]uint16) {
	lines := [][]uint16{nil}
	hash := map[string]int{}
	munge := func(text []uint16, maxLines int) []uint16 {
		var chars []uint16
		lineStart, lineEnd := 0, -1
		for lineEnd < len(text)-1 {
			lineEnd = indexOf(text, []uint16{'\n'}, lineStart)
			if lineEnd == -1 {
				lineEnd = len(text) - 1
			}
			line := sub(text, lineStart, lineEnd+1)
			key := string(u16bytes(line))
			if n, ok := hash[key]; ok {
				chars = append(chars, uint16(n))
			} else {
				if len(lines) == maxLines {
					line = from(text, lineStart)
					lineEnd = len(text)
					key = string(u16bytes(line))
				}
				chars = append(chars, uint16(len(lines)))
				hash[key] = len(lines)
				lines = append(lines, line)
			}
			lineStart = lineEnd + 1
		}
		return chars
	}
	c1 := munge(text1, 40000)
	c2 := munge(text2, 65535)
	return c1, c2, lines
}

func u16bytes(s []uint16) []byte {
	b := make([]byte, 2*len(s))
	for i, c := range s {
		b[2*i] = byte(c >> 8)
		b[2*i+1] = byte(c)
	}
	return b
}

func charsToLines(diffs []Diff, lines [][]uint16) {
	for i := range diffs {
		var text []uint16
		for _, c := range diffs[i].Text {
			text = append(text, lines[c]...)
		}
		diffs[i].Text = text
	}
}

func commonPrefix(a, b []uint16) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func commonSuffix(a, b []uint16) int {
	la, lb := len(a), len(b)
	n := min(la, lb)
	for i := 1; i <= n; i++ {
		if a[la-i] != b[lb-i] {
			return i - 1
		}
	}
	return n
}

func commonOverlap(text1, text2 []uint16) int {
	l1, l2 := len(text1), len(text2)
	if l1 == 0 || l2 == 0 {
		return 0
	}
	if l1 > l2 {
		text1 = from(text1, l1-l2)
	} else if l1 < l2 {
		text2 = sub(text2, 0, l1)
	}
	length := min(l1, l2)
	if eq(text1, text2) {
		return length
	}
	best, n := 0, 1
	for {
		pattern := from(text1, length-n)
		found := indexOf(text2, pattern, 0)
		if found == -1 {
			return best
		}
		n += found
		if found == 0 || eq(from(text1, length-n), sub(text2, 0, n)) {
			best = n
			n++
		}
	}
}

func (d *DMP) halfMatch(text1, text2 []uint16) [][]uint16 {
	if d.DiffTimeout <= 0 {
		return nil
	}
	long, short := text1, text2
	if len(text1) <= len(text2) {
		long, short = text2, text1
	}
	if len(long) < 4 || len(short)*2 < len(long) {
		return nil
	}
	halfMatchI := func(i int) [][]uint16 {
		seed := sub(long, i, i+len(long)/4)
		j := -1
		var best []uint16
		var bestLA, bestLB, bestSA, bestSB []uint16
		for {
			j = indexOf(short, seed, j+1)
			if j == -1 {
				break
			}
			prefixLength := commonPrefix(from(long, i), from(short, j))
			suffixLength := commonSuffix(sub(long, 0, i), sub(short, 0, j))
			if len(best) < suffixLength+prefixLength {
				best = cat(sub(short, j-suffixLength, j), sub(short, j, j+prefixLength))
				bestLA = sub(long, 0, i-suffixLength)
				bestLB = from(long, i+prefixLength)
				bestSA = sub(short, 0, j-suffixLength)
				bestSB = from(short, j+prefixLength)
			}
		}
		if len(best)*2 >= len(long) {
			return [][]uint16{bestLA, bestLB, bestSA, bestSB, best}
		}
		return nil
	}
	hm1 := halfMatchI((len(long) + 3) / 4)
	hm2 := halfMatchI((len(long) + 1) / 2)
	var hm [][]uint16
	switch {
	case hm1 == nil && hm2 == nil:
		return nil
	case hm2 == nil:
		hm = hm1
	case hm1 == nil:
		hm = hm2
	case len(hm1[4]) > len(hm2[4]):
		hm = hm1
	default:
		hm = hm2
	}
	if len(text1) > len(text2) {
		return [][]uint16{hm[0], hm[1], hm[2], hm[3], hm[4]}
	}
	return [][]uint16{hm[2], hm[3], hm[0], hm[1], hm[4]}
}

// CleanupSemantic is diff_cleanupSemantic.
func (d *DMP) CleanupSemantic(diffs []Diff) []Diff {
	changes := false
	eqs := &stack{}
	var lastEquality []uint16
	pointer := 0
	li1, ld1, li2, ld2 := 0, 0, 0, 0
	for pointer < len(diffs) {
		if diffs[pointer].Op == Equal {
			eqs.push(pointer)
			li1, ld1 = li2, ld2
			li2, ld2 = 0, 0
			lastEquality = diffs[pointer].Text
		} else {
			if diffs[pointer].Op == Insert {
				li2 += len(diffs[pointer].Text)
			} else {
				ld2 += len(diffs[pointer].Text)
			}
			if len(lastEquality) > 0 && len(lastEquality) <= max(li1, ld1) && len(lastEquality) <= max(li2, ld2) {
				at := eqs.top()
				diffs = splice(diffs, at, 0, Diff{Delete, lastEquality})
				diffs[at+1].Op = Insert
				eqs.n -= 2
				if eqs.n > 0 {
					pointer = eqs.top()
				} else {
					pointer = -1
				}
				li1, ld1, li2, ld2 = 0, 0, 0, 0
				lastEquality = nil
				changes = true
			}
		}
		pointer++
	}
	if changes {
		diffs = d.cleanupMerge(diffs)
	}
	diffs = d.CleanupSemanticLossless(diffs)
	pointer = 1
	for pointer < len(diffs) {
		if diffs[pointer-1].Op == Delete && diffs[pointer].Op == Insert {
			deletion := diffs[pointer-1].Text
			insertion := diffs[pointer].Text
			o1 := commonOverlap(deletion, insertion)
			o2 := commonOverlap(insertion, deletion)
			if o1 >= o2 {
				if float64(o1) >= float64(len(deletion))/2 || float64(o1) >= float64(len(insertion))/2 {
					diffs = splice(diffs, pointer, 0, Diff{Equal, sub(insertion, 0, o1)})
					diffs[pointer-1].Text = sub(deletion, 0, len(deletion)-o1)
					diffs[pointer+1].Text = from(insertion, o1)
					pointer++
				}
			} else if float64(o2) >= float64(len(deletion))/2 || float64(o2) >= float64(len(insertion))/2 {
				diffs = splice(diffs, pointer, 0, Diff{Equal, sub(deletion, 0, o2)})
				diffs[pointer-1].Op = Insert
				diffs[pointer-1].Text = sub(insertion, 0, len(insertion)-o2)
				diffs[pointer+1].Op = Delete
				diffs[pointer+1].Text = from(deletion, o2)
				pointer++
			}
			pointer++
		}
		pointer++
	}
	return diffs
}

// stack is the JavaScript "equalities" array with its own length counter,
// which can go below zero (then items are stored at negative indices).
type stack struct {
	n     int
	items map[int]int
}

func (s *stack) push(v int) {
	if s.items == nil {
		s.items = map[int]int{}
	}
	s.items[s.n] = v
	s.n++
}

func (s *stack) top() int { return s.items[s.n-1] }

func isAlnum(c uint16) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// isSpace is JavaScript's /\s/ for one UTF-16 unit.
func isSpace(c uint16) bool {
	switch c {
	case '\t', '\n', 0x0B, '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return c >= 0x2000 && c <= 0x200A
}

func hasSuffix(s []uint16, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		if s[len(s)-len(suffix)+i] != uint16(suffix[i]) {
			return false
		}
	}
	return true
}

func hasPrefix(s []uint16, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if s[i] != uint16(prefix[i]) {
			return false
		}
	}
	return true
}

func semanticScore(one, two []uint16) int {
	if len(one) == 0 || len(two) == 0 {
		return 6
	}
	c1, c2 := one[len(one)-1], two[0]
	nonAlnum1, nonAlnum2 := !isAlnum(c1), !isAlnum(c2)
	ws1 := nonAlnum1 && isSpace(c1)
	ws2 := nonAlnum2 && isSpace(c2)
	lb1 := ws1 && (c1 == '\r' || c1 == '\n')
	lb2 := ws2 && (c2 == '\r' || c2 == '\n')
	blank1 := lb1 && (hasSuffix(one, "\n\n") || hasSuffix(one, "\n\r\n"))
	blank2 := lb2 && (hasPrefix(two, "\n\n") || hasPrefix(two, "\r\n\n") || hasPrefix(two, "\n\r\n") || hasPrefix(two, "\r\n\r\n"))
	switch {
	case blank1 || blank2:
		return 5
	case lb1 || lb2:
		return 4
	case nonAlnum1 && !ws1 && ws2:
		return 3
	case ws1 || ws2:
		return 2
	case nonAlnum1 || nonAlnum2:
		return 1
	}
	return 0
}

// CleanupSemanticLossless is diff_cleanupSemanticLossless.
func (d *DMP) CleanupSemanticLossless(diffs []Diff) []Diff {
	pointer := 1
	for pointer < len(diffs)-1 {
		if diffs[pointer-1].Op == Equal && diffs[pointer+1].Op == Equal {
			equality1 := diffs[pointer-1].Text
			edit := diffs[pointer].Text
			equality2 := diffs[pointer+1].Text
			if n := commonSuffix(equality1, edit); n > 0 {
				common := from(edit, len(edit)-n)
				equality1 = sub(equality1, 0, len(equality1)-n)
				edit = cat(common, sub(edit, 0, len(edit)-n))
				equality2 = cat(common, equality2)
			}
			bestEquality1, bestEdit, bestEquality2 := equality1, edit, equality2
			bestScore := semanticScore(equality1, edit) + semanticScore(edit, equality2)
			// JavaScript compares charAt(0), which is "" for an empty string.
			for len(edit) > 0 && len(equality2) > 0 && edit[0] == equality2[0] {
				equality1 = cat(equality1, edit[:1])
				edit = cat(edit[1:], equality2[:1])
				equality2 = equality2[1:]
				score := semanticScore(equality1, edit) + semanticScore(edit, equality2)
				if score >= bestScore {
					bestScore = score
					bestEquality1, bestEdit, bestEquality2 = equality1, edit, equality2
				}
			}
			if !eq(diffs[pointer-1].Text, bestEquality1) {
				if len(bestEquality1) > 0 {
					diffs[pointer-1].Text = bestEquality1
				} else {
					diffs = splice(diffs, pointer-1, 1)
					pointer--
				}
				diffs[pointer].Text = bestEdit
				if len(bestEquality2) > 0 {
					diffs[pointer+1].Text = bestEquality2
				} else {
					diffs = splice(diffs, pointer+1, 1)
					pointer--
				}
			}
		}
		pointer++
	}
	return diffs
}

// CleanupEfficiency is diff_cleanupEfficiency.
func (d *DMP) CleanupEfficiency(diffs []Diff) []Diff {
	changes := false
	eqs := &stack{}
	var lastEquality []uint16
	pointer := 0
	preIns, preDel, postIns, postDel := false, false, false, false
	b := func(x bool) int {
		if x {
			return 1
		}
		return 0
	}
	for pointer < len(diffs) {
		if diffs[pointer].Op == Equal {
			if len(diffs[pointer].Text) < d.DiffEditCost && (postIns || postDel) {
				eqs.push(pointer)
				preIns, preDel = postIns, postDel
				lastEquality = diffs[pointer].Text
			} else {
				eqs.n = 0
				lastEquality = nil
			}
			postIns, postDel = false, false
		} else {
			if diffs[pointer].Op == Delete {
				postDel = true
			} else {
				postIns = true
			}
			if len(lastEquality) > 0 && ((preIns && preDel && postIns && postDel) ||
				(float64(len(lastEquality)) < float64(d.DiffEditCost)/2 && b(preIns)+b(preDel)+b(postIns)+b(postDel) == 3)) {
				at := eqs.top()
				diffs = splice(diffs, at, 0, Diff{Delete, lastEquality})
				diffs[at+1].Op = Insert
				eqs.n--
				lastEquality = nil
				if preIns && preDel {
					postIns, postDel = true, true
					eqs.n = 0
				} else {
					eqs.n--
					if eqs.n > 0 {
						pointer = eqs.top()
					} else {
						pointer = -1
					}
					postIns, postDel = false, false
				}
				changes = true
			}
		}
		pointer++
	}
	if changes {
		diffs = d.cleanupMerge(diffs)
	}
	return diffs
}

func (d *DMP) cleanupMerge(diffs []Diff) []Diff {
	diffs = append(diffs, Diff{Equal, nil})
	pointer, countDelete, countInsert := 0, 0, 0
	var textDelete, textInsert []uint16
	for pointer < len(diffs) {
		switch diffs[pointer].Op {
		case Insert:
			countInsert++
			textInsert = cat(textInsert, diffs[pointer].Text)
			pointer++
		case Delete:
			countDelete++
			textDelete = cat(textDelete, diffs[pointer].Text)
			pointer++
		case Equal:
			if countDelete+countInsert > 1 {
				if countDelete != 0 && countInsert != 0 {
					if n := commonPrefix(textInsert, textDelete); n != 0 {
						at := pointer - countDelete - countInsert
						if at > 0 && diffs[at-1].Op == Equal {
							diffs[at-1].Text = cat(diffs[at-1].Text, sub(textInsert, 0, n))
						} else {
							diffs = splice(diffs, 0, 0, Diff{Equal, sub(textInsert, 0, n)})
							pointer++
						}
						textInsert = from(textInsert, n)
						textDelete = from(textDelete, n)
					}
					if n := commonSuffix(textInsert, textDelete); n != 0 {
						diffs[pointer].Text = cat(from(textInsert, len(textInsert)-n), diffs[pointer].Text)
						textInsert = sub(textInsert, 0, len(textInsert)-n)
						textDelete = sub(textDelete, 0, len(textDelete)-n)
					}
				}
				pointer -= countDelete + countInsert
				diffs = splice(diffs, pointer, countDelete+countInsert)
				if len(textDelete) > 0 {
					diffs = splice(diffs, pointer, 0, Diff{Delete, textDelete})
					pointer++
				}
				if len(textInsert) > 0 {
					diffs = splice(diffs, pointer, 0, Diff{Insert, textInsert})
					pointer++
				}
				pointer++
			} else if pointer != 0 && diffs[pointer-1].Op == Equal {
				diffs[pointer-1].Text = cat(diffs[pointer-1].Text, diffs[pointer].Text)
				diffs = splice(diffs, pointer, 1)
			} else {
				pointer++
			}
			countInsert, countDelete = 0, 0
			textDelete, textInsert = nil, nil
		}
	}
	if len(diffs[len(diffs)-1].Text) == 0 {
		diffs = diffs[:len(diffs)-1]
	}
	changes := false
	pointer = 1
	for pointer < len(diffs)-1 {
		if diffs[pointer-1].Op == Equal && diffs[pointer+1].Op == Equal {
			prev, cur, next := diffs[pointer-1].Text, diffs[pointer].Text, diffs[pointer+1].Text
			if eq(from(cur, len(cur)-len(prev)), prev) {
				diffs[pointer].Text = cat(prev, sub(cur, 0, len(cur)-len(prev)))
				diffs[pointer+1].Text = cat(prev, next)
				diffs = splice(diffs, pointer-1, 1)
				changes = true
			} else if eq(sub(cur, 0, len(next)), next) {
				diffs[pointer-1].Text = cat(prev, next)
				diffs[pointer].Text = cat(from(cur, len(next)), next)
				diffs = splice(diffs, pointer+1, 1)
				changes = true
			}
		}
		pointer++
	}
	if changes {
		diffs = d.cleanupMerge(diffs)
	}
	return diffs
}

// cleanupSplitSurrogates is the fork's diff_cleanupSplitSurrogates, quirks
// included (the last high surrogate is remembered across diffs).
func cleanupSplitSurrogates(diffs []Diff) []Diff {
	var lastEnd uint16
	hasLastEnd := false
	for x := 0; x < len(diffs); x++ {
		text := diffs[x].Text
		if len(text) == 0 {
			diffs = splice(diffs, x, 1)
			x--
			continue
		}
		top, end := text[0], text[len(text)-1]
		if isHigh(end) {
			lastEnd, hasLastEnd = end, true
			text = text[: len(text)-1 : len(text)-1]
		}
		if hasLastEnd && isHigh(lastEnd) && isLow(top) {
			text = cat([]uint16{lastEnd}, text)
		}
		diffs[x].Text = text
		if len(text) == 0 {
			diffs = splice(diffs, x, 1)
			x--
		}
	}
	return diffs
}

func xIndex(diffs []Diff, loc int) int {
	chars1, chars2, last1, last2 := 0, 0, 0, 0
	x := 0
	for ; x < len(diffs); x++ {
		if diffs[x].Op != Insert {
			chars1 += len(diffs[x].Text)
		}
		if diffs[x].Op != Delete {
			chars2 += len(diffs[x].Text)
		}
		if chars1 > loc {
			break
		}
		last1, last2 = chars1, chars2
	}
	if len(diffs) != x && diffs[x].Op == Delete {
		return last2
	}
	return last2 + (loc - last1)
}

func text1Of(diffs []Diff) []uint16 {
	var out []uint16
	for _, d := range diffs {
		if d.Op != Insert {
			out = append(out, d.Text...)
		}
	}
	return out
}

func text2Of(diffs []Diff) []uint16 {
	var out []uint16
	for _, d := range diffs {
		if d.Op != Delete {
			out = append(out, d.Text...)
		}
	}
	return out
}

func levenshtein(diffs []Diff) int {
	lev, ins, del := 0, 0, 0
	for _, d := range diffs {
		switch d.Op {
		case Insert:
			ins += len(d.Text)
		case Delete:
			del += len(d.Text)
		case Equal:
			lev += max(ins, del)
			ins, del = 0, 0
		}
	}
	return lev + max(ins, del)
}

// ---------------------------------------------------------------- match

func (d *DMP) matchMain(text, pattern []uint16, loc int) int {
	loc = max(0, min(loc, len(text)))
	switch {
	case eq(text, pattern):
		return 0
	case len(text) == 0:
		return -1
	case eq(sub(text, loc, loc+len(pattern)), pattern):
		return loc
	}
	return d.matchBitap(text, pattern, loc)
}

func (d *DMP) matchBitap(text, pattern []uint16, loc int) int {
	if len(pattern) > d.MatchMaxBits {
		panic("dmp: pattern too long")
	}
	s := map[uint16]int32{}
	for _, c := range pattern {
		s[c] = 0
	}
	for i, c := range pattern {
		s[c] |= int32(1) << uint(len(pattern)-i-1)
	}
	score := func(e, x int) float64 {
		accuracy := float64(e) / float64(len(pattern))
		proximity := loc - x
		if proximity < 0 {
			proximity = -proximity
		}
		if d.MatchDistance == 0 {
			if proximity != 0 {
				return 1.0
			}
			return accuracy
		}
		return accuracy + float64(proximity)/float64(d.MatchDistance)
	}
	threshold := d.MatchThreshold
	bestLoc := indexOf(text, pattern, loc)
	if bestLoc != -1 {
		threshold = math.Min(score(0, bestLoc), threshold)
		bestLoc = lastIndexOf(text, pattern, loc+len(pattern))
		if bestLoc != -1 {
			threshold = math.Min(score(0, bestLoc), threshold)
		}
	}
	matchmask := int32(1) << uint(len(pattern)-1)
	bestLoc = -1
	binMax := len(pattern) + len(text)
	var lastRd []int32
	at := func(a []int32, i int) int32 {
		if i >= 0 && i < len(a) {
			return a[i]
		}
		return 0
	}
	for dd := 0; dd < len(pattern); dd++ {
		binMin, binMid := 0, binMax
		for binMin < binMid {
			if score(dd, loc+binMid) <= threshold {
				binMin = binMid
			} else {
				binMax = binMid
			}
			binMid = (binMax-binMin)/2 + binMin
		}
		binMax = binMid
		start := max(1, loc-binMid+1)
		finish := min(loc+binMid, len(text)) + len(pattern)
		rd := make([]int32, finish+2)
		rd[finish+1] = (int32(1) << uint(dd)) - 1
		for j := finish; j >= start; j-- {
			var charMatch int32
			if j-1 < len(text) {
				charMatch = s[text[j-1]]
			}
			if dd == 0 {
				rd[j] = ((rd[j+1] << 1) | 1) & charMatch
			} else {
				rd[j] = (((rd[j+1] << 1) | 1) & charMatch) | (((at(lastRd, j+1) | at(lastRd, j)) << 1) | 1) | at(lastRd, j+1)
			}
			if rd[j]&matchmask != 0 {
				sc := score(dd, j-1)
				if sc <= threshold {
					threshold = sc
					bestLoc = j - 1
					if bestLoc > loc {
						start = max(1, 2*loc-bestLoc)
					} else {
						break
					}
				}
			}
		}
		if score(dd+1, loc) > threshold {
			break
		}
		lastRd = rd
	}
	return bestLoc
}

// ---------------------------------------------------------------- patch

func (d *DMP) addContext(p *Patch, text []uint16) {
	if len(text) == 0 {
		return
	}
	pattern := sub(text, p.Start2, p.Start2+p.Length1)
	padding := 0
	for indexOf(text, pattern, 0) != lastIndexOf(text, pattern, len(text)) && len(pattern) < d.MatchMaxBits-d.PatchMargin-d.PatchMargin {
		padding += d.PatchMargin
		pattern = sub(text, p.Start2-padding, p.Start2+p.Length1+padding)
	}
	padding += d.PatchMargin
	if p.Start2-padding > 0 && isLow(text[p.Start2-padding]) {
		padding++
	}
	prefix := sub(text, p.Start2-padding, p.Start2)
	if len(prefix) > 0 {
		p.Diffs = append([]Diff{{Equal, prefix}}, p.Diffs...)
	}
	if p.Start2+p.Length1+padding < len(text) && isHigh(text[p.Start2+p.Length1+padding]) {
		padding++
	}
	suffix := sub(text, p.Start2+p.Length1, p.Start2+p.Length1+padding)
	if len(suffix) > 0 {
		p.Diffs = append(p.Diffs, Diff{Equal, suffix})
	}
	p.Start1 -= len(prefix)
	p.Start2 -= len(prefix)
	p.Length1 += len(prefix) + len(suffix)
	p.Length2 += len(prefix) + len(suffix)
}

// PatchMake is patch_make(text1, text2).
func (d *DMP) PatchMake(text1, text2 []uint16) []Patch {
	diffs := d.DiffMain(text1, text2, true)
	if len(diffs) > 2 {
		diffs = d.CleanupSemantic(diffs)
		diffs = d.CleanupEfficiency(diffs)
	}
	if len(diffs) == 0 {
		return nil
	}
	diffs = cleanupSplitSurrogates(diffs)
	var patches []Patch
	p := Patch{}
	charCount1, charCount2 := 0, 0
	prepatch, postpatch := text1, text1
	for x, df := range diffs {
		if len(p.Diffs) == 0 && df.Op != Equal {
			p.Start1 = charCount1
			p.Start2 = charCount2
		}
		switch df.Op {
		case Insert:
			p.Diffs = append(p.Diffs, df)
			p.Length2 += len(df.Text)
			postpatch = cat(sub(postpatch, 0, charCount2), df.Text, from(postpatch, charCount2))
		case Delete:
			p.Length1 += len(df.Text)
			p.Diffs = append(p.Diffs, df)
			postpatch = cat(sub(postpatch, 0, charCount2), from(postpatch, charCount2+len(df.Text)))
		case Equal:
			if len(df.Text) <= 2*d.PatchMargin && len(p.Diffs) > 0 && len(diffs) != x+1 {
				p.Diffs = append(p.Diffs, df)
				p.Length1 += len(df.Text)
				p.Length2 += len(df.Text)
			} else if len(df.Text) >= 2*d.PatchMargin && len(p.Diffs) > 0 {
				d.addContext(&p, prepatch)
				patches = append(patches, p)
				p = Patch{}
				prepatch = postpatch
				charCount1 = charCount2
			}
		}
		if df.Op != Insert {
			charCount1 += len(df.Text)
		}
		if df.Op != Delete {
			charCount2 += len(df.Text)
		}
	}
	if len(p.Diffs) > 0 {
		d.addContext(&p, prepatch)
		patches = append(patches, p)
	}
	return patches
}

func deepCopy(patches []Patch) []Patch {
	out := make([]Patch, len(patches))
	for i, p := range patches {
		c := p
		c.Diffs = append([]Diff(nil), p.Diffs...)
		out[i] = c
	}
	return out
}

// PatchApply is patch_apply: the new text and whether each patch applied.
func (d *DMP) PatchApply(patches []Patch, text []uint16) ([]uint16, []bool) {
	if len(patches) == 0 {
		return text, nil
	}
	patches = deepCopy(patches)
	nullPadding := d.addPadding(patches)
	text = cat(nullPadding, text, nullPadding)
	patches = d.splitMax(patches)
	delta := 0
	results := make([]bool, len(patches))
	for x := range patches {
		expected := patches[x].Start2 + delta
		text1 := text1Of(patches[x].Diffs)
		var startLoc int
		endLoc := -1
		if len(text1) > d.MatchMaxBits {
			startLoc = d.matchMain(text, sub(text1, 0, d.MatchMaxBits), expected)
			if startLoc != -1 {
				endLoc = d.matchMain(text, from(text1, len(text1)-d.MatchMaxBits), expected+len(text1)-d.MatchMaxBits)
				if endLoc == -1 || startLoc >= endLoc {
					startLoc = -1
				}
			}
		} else {
			startLoc = d.matchMain(text, text1, expected)
		}
		if startLoc == -1 {
			results[x] = false
			delta -= patches[x].Length2 - patches[x].Length1
			continue
		}
		results[x] = true
		delta = startLoc - expected
		var text2 []uint16
		if endLoc == -1 {
			text2 = sub(text, startLoc, startLoc+len(text1))
		} else {
			text2 = sub(text, startLoc, endLoc+d.MatchMaxBits)
		}
		if eq(text1, text2) {
			text = cat(sub(text, 0, startLoc), text2Of(patches[x].Diffs), from(text, startLoc+len(text1)))
			continue
		}
		diffs := d.DiffMain(text1, text2, false)
		if len(text1) > d.MatchMaxBits && float64(levenshtein(diffs))/float64(len(text1)) > d.PatchDeleteThreshold {
			results[x] = false
			continue
		}
		diffs = d.CleanupSemanticLossless(diffs)
		index1, index2 := 0, 0
		for _, mod := range patches[x].Diffs {
			if mod.Op != Equal {
				index2 = xIndex(diffs, index1)
			}
			if mod.Op == Insert {
				text = cat(sub(text, 0, startLoc+index2), mod.Text, from(text, startLoc+index2))
			} else if mod.Op == Delete {
				text = cat(sub(text, 0, startLoc+index2), from(text, startLoc+xIndex(diffs, index1+len(mod.Text))))
			}
			if mod.Op != Delete {
				index1 += len(mod.Text)
			}
		}
	}
	return sub(text, len(nullPadding), len(text)-len(nullPadding)), results
}

func (d *DMP) addPadding(patches []Patch) []uint16 {
	n := d.PatchMargin
	padding := make([]uint16, n)
	for i := range padding {
		padding[i] = uint16(i + 1)
	}
	for i := range patches {
		patches[i].Start1 += n
		patches[i].Start2 += n
	}
	p := &patches[0]
	if len(p.Diffs) == 0 || p.Diffs[0].Op != Equal {
		p.Diffs = append([]Diff{{Equal, padding}}, p.Diffs...)
		p.Start1 -= n
		p.Start2 -= n
		p.Length1 += n
		p.Length2 += n
	} else if n > len(p.Diffs[0].Text) {
		extra := n - len(p.Diffs[0].Text)
		p.Diffs[0].Text = cat(from(padding, len(p.Diffs[0].Text)), p.Diffs[0].Text)
		p.Start1 -= extra
		p.Start2 -= extra
		p.Length1 += extra
		p.Length2 += extra
	}
	p = &patches[len(patches)-1]
	last := len(p.Diffs) - 1
	if len(p.Diffs) == 0 || p.Diffs[last].Op != Equal {
		p.Diffs = append(p.Diffs, Diff{Equal, padding})
		p.Length1 += n
		p.Length2 += n
	} else if n > len(p.Diffs[last].Text) {
		extra := n - len(p.Diffs[last].Text)
		p.Diffs[last].Text = cat(p.Diffs[last].Text, sub(padding, 0, extra))
		p.Length1 += extra
		p.Length2 += extra
	}
	return padding
}

func (d *DMP) splitMax(patches []Patch) []Patch {
	size := d.MatchMaxBits
	for x := 0; x < len(patches); x++ {
		if patches[x].Length1 <= size {
			continue
		}
		big := patches[x]
		big.Diffs = append([]Diff(nil), big.Diffs...)
		patches = append(patches[:x:x], patches[x+1:]...)
		x--
		start1, start2 := big.Start1, big.Start2
		var precontext []uint16
		for len(big.Diffs) != 0 {
			p := Patch{}
			empty := true
			p.Start1 = start1 - len(precontext)
			p.Start2 = start2 - len(precontext)
			if len(precontext) > 0 {
				p.Length1, p.Length2 = len(precontext), len(precontext)
				p.Diffs = append(p.Diffs, Diff{Equal, precontext})
			}
			for len(big.Diffs) != 0 && p.Length1 < size-d.PatchMargin {
				op, text := big.Diffs[0].Op, big.Diffs[0].Text
				switch {
				case op == Insert:
					p.Length2 += len(text)
					start2 += len(text)
					p.Diffs = append(p.Diffs, big.Diffs[0])
					big.Diffs = big.Diffs[1:]
					empty = false
				case op == Delete && len(p.Diffs) == 1 && p.Diffs[0].Op == Equal && len(text) > 2*size:
					p.Length1 += len(text)
					start1 += len(text)
					empty = false
					p.Diffs = append(p.Diffs, Diff{op, text})
					big.Diffs = big.Diffs[1:]
				default:
					text = sub(text, 0, size-p.Length1-d.PatchMargin)
					p.Length1 += len(text)
					start1 += len(text)
					if op == Equal {
						p.Length2 += len(text)
						start2 += len(text)
					} else {
						empty = false
					}
					p.Diffs = append(p.Diffs, Diff{op, text})
					if eq(text, big.Diffs[0].Text) {
						big.Diffs = big.Diffs[1:]
					} else {
						big.Diffs[0].Text = from(big.Diffs[0].Text, len(text))
					}
				}
			}
			precontext = text2Of(p.Diffs)
			precontext = from(precontext, len(precontext)-d.PatchMargin)
			postcontext := sub(text1Of(big.Diffs), 0, d.PatchMargin)
			if len(postcontext) > 0 {
				p.Length1 += len(postcontext)
				p.Length2 += len(postcontext)
				if n := len(p.Diffs); n != 0 && p.Diffs[n-1].Op == Equal {
					p.Diffs[n-1].Text = cat(p.Diffs[n-1].Text, postcontext)
				} else {
					p.Diffs = append(p.Diffs, Diff{Equal, postcontext})
				}
			}
			if !empty {
				x++
				patches = append(patches[:x:x], append([]Patch{p}, patches[x:]...)...)
			}
		}
	}
	return patches
}

// PatchToText is patch_toText. Text with a lone surrogate gives an error, as
// encodeURI throws for it in JavaScript.
func (d *DMP) PatchToText(patches []Patch) ([]uint16, error) {
	var b strings.Builder
	for i := range patches {
		p := &patches[i]
		coords := func(start, length int) string {
			switch length {
			case 0:
				return strconv.Itoa(start) + ",0"
			case 1:
				return strconv.Itoa(start + 1)
			}
			return strconv.Itoa(start+1) + "," + strconv.Itoa(length)
		}
		var hunk strings.Builder
		hunk.WriteString("@@ -" + coords(p.Start1, p.Length1) + " +" + coords(p.Start2, p.Length2) + " @@\n")
		p.Diffs = cleanupSplitSurrogates(p.Diffs)
		for _, df := range p.Diffs {
			switch df.Op {
			case Insert:
				hunk.WriteByte('+')
			case Delete:
				hunk.WriteByte('-')
			default:
				hunk.WriteByte(' ')
			}
			enc, err := encodeURI(df.Text)
			if err != nil {
				return nil, err
			}
			hunk.WriteString(enc)
			hunk.WriteByte('\n')
		}
		b.WriteString(strings.ReplaceAll(hunk.String(), "%20", " "))
	}
	return asciiUnits(b.String()), nil
}

func asciiUnits(s string) []uint16 {
	out := make([]uint16, len(s))
	for i := 0; i < len(s); i++ {
		out[i] = uint16(s[i])
	}
	return out
}

// PatchFromText is patch_fromText.
func (d *DMP) PatchFromText(textline []uint16) ([]Patch, error) {
	var patches []Patch
	if len(textline) == 0 {
		return patches, nil
	}
	var lines [][]uint16
	startLine := 0
	for i, c := range textline {
		if c == '\n' {
			lines = append(lines, textline[startLine:i])
			startLine = i + 1
		}
	}
	lines = append(lines, textline[startLine:])
	pointer := 0
	for pointer < len(lines) {
		start1, len1, start2, len2, ok := parseHeader(lines[pointer])
		if !ok {
			return nil, errors.New("invalid patch string: " + unitsToString(lines[pointer]))
		}
		p := Patch{Start1: start1, Length1: len1, Start2: start2, Length2: len2}
		pointer++
		for pointer < len(lines) {
			line := lines[pointer]
			if len(line) == 0 {
				pointer++
				continue
			}
			sign := line[0]
			if sign == '@' {
				break
			}
			text, err := decodeURI(line[1:])
			if err != nil {
				return nil, errors.New("illegal escape in patch_fromText: " + unitsToString(line))
			}
			switch sign {
			case '-':
				p.Diffs = append(p.Diffs, Diff{Delete, text})
			case '+':
				p.Diffs = append(p.Diffs, Diff{Insert, text})
			case ' ':
				p.Diffs = append(p.Diffs, Diff{Equal, text})
			default:
				return nil, errors.New("invalid patch mode in: " + unitsToString(line))
			}
			pointer++
		}
		patches = append(patches, p)
	}
	return patches, nil
}

func unitsToString(u []uint16) string {
	r := make([]rune, len(u))
	for i, c := range u {
		r[i] = rune(c)
	}
	return string(r)
}

// parseHeader reads /^@@ -(\d+),?(\d*) \+(\d+),?(\d*) @@$/.
func parseHeader(line []uint16) (start1, len1, start2, len2 int, ok bool) {
	s := unitsToString(line)
	if !strings.HasPrefix(s, "@@ -") || !strings.HasSuffix(s, " @@") || len(s) < 8 {
		return 0, 0, 0, 0, false
	}
	body := s[4 : len(s)-3]
	left, right, found := strings.Cut(body, " +")
	if !found {
		return 0, 0, 0, 0, false
	}
	parse := func(part string) (int, int, bool) {
		a, b, hasComma := strings.Cut(part, ",")
		if a == "" || !allDigits(a) || !allDigits(b) || (hasComma && strings.Contains(b, ",")) {
			return 0, 0, false
		}
		start, err := strconv.Atoi(a)
		if err != nil {
			return 0, 0, false
		}
		switch {
		case b == "":
			return start - 1, 1, true
		case b == "0":
			return start, 0, true
		}
		n, err := strconv.Atoi(b)
		if err != nil {
			return 0, 0, false
		}
		return start - 1, n, true
	}
	var ok1, ok2 bool
	start1, len1, ok1 = parse(left)
	start2, len2, ok2 = parse(right)
	return start1, len1, start2, len2, ok1 && ok2
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
