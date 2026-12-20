package jsondiffpatch

import (
	"regexp"
	"strings"

	"github.com/Abdulmoueed6Alvi/go-jsondiffpatch/internal/dmp"
)

// makeTextDiff is jsondiffpatch's text diff: diff-match-patch's
// patch_toText(patch_make(a, b)).
// It reports false when the text cannot be written as a text diff (a lone
// surrogate, where JavaScript's encodeURI throws).
func makeTextDiff(a, b string) (string, bool) {
	d := dmp.New()
	text, err := d.PatchToText(d.PatchMake(toUTF16(a), toUTF16(b)))
	if err != nil {
		return "", false
	}
	return fromUTF16(text), true
}

func applyTextDiff(text, patch string) (any, error) {
	d := dmp.New()
	patches, err := d.PatchFromText(toUTF16(patch))
	if err != nil {
		return nil, patchErr("invalid text diff: %v", err)
	}
	out, applied := d.PatchApply(patches, toUTF16(text))
	for _, ok := range applied {
		if !ok {
			return nil, patchErr("text patch failed")
		}
	}
	return fromUTF16(out), nil
}

var textHeader = regexp.MustCompile(`^@@ +-(\d+),(\d+) +\+(\d+),(\d+) +@@$`)

func reverseTextDelta(delta string) string {
	lines := strings.Split(delta, "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		switch line[0] {
		case '@':
			if m := textHeader.FindStringSubmatch(line); m != nil {
				lines[i] = "@@ -" + m[3] + "," + m[4] + " +" + m[1] + "," + m[2] + " @@"
			}
		case '+':
			lines[i] = "-" + line[1:]
			if i > 0 && strings.HasPrefix(lines[i-1], "+") {
				lines[i], lines[i-1] = lines[i-1], lines[i]
			}
		case '-':
			lines[i] = "+" + line[1:]
		}
	}
	return strings.Join(lines, "\n")
}
