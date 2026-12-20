package jsondiffpatch

import "testing"

func benchScenarios() []scenario {
	all := makeScenarios(120, 5)
	var out []scenario
	for _, s := range all {
		if s.options == nil {
			out = append(out, s)
		}
	}
	return out
}

func BenchmarkDiff(b *testing.B) {
	s := benchScenarios()
	dp := New(Options{})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := s[i%len(s)]
		dp.Diff(x.left, x.right)
	}
}

func BenchmarkTextDiff(b *testing.B) {
	dp := New(Options{TextDiff: true})
	left := longText + longText + longText
	right := left[:100] + " inserted words " + left[120:]
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dp.Diff(left, right)
	}
}
