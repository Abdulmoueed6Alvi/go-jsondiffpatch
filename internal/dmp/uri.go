// Copyright 2018 The diff-match-patch Authors. Ported to Go by Abdul Moueed Alvi, 2026.
// Licensed under the Apache License, Version 2.0 (see LICENSE in this directory).

package dmp

import (
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const hexUpper = "0123456789ABCDEF"

// encodeURI is JavaScript's encodeURI on UTF-16 text.
func encodeURI(text []uint16) (string, error) {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c < 0x80 {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'();/?:@&=+$,#", byte(c)) >= 0 {
				b.WriteByte(byte(c))
				continue
			}
		}
		var r rune
		switch {
		case isLow(c):
			return "", errors.New("URI malformed")
		case isHigh(c):
			if i+1 >= len(text) || !isLow(text[i+1]) {
				return "", errors.New("URI malformed")
			}
			r = utf16.DecodeRune(rune(c), rune(text[i+1]))
			i++
		default:
			r = rune(c)
		}
		var buf [4]byte
		n := utf8.EncodeRune(buf[:], r)
		for _, x := range buf[:n] {
			b.WriteByte('%')
			b.WriteByte(hexUpper[x>>4])
			b.WriteByte(hexUpper[x&0xF])
		}
	}
	return b.String(), nil
}

func hexVal(c uint16) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

var errMalformed = errors.New("URI malformed")

// decodeURI is JavaScript's decodeURI: escapes of ;/?:@&=+$,# stay as they are.
func decodeURI(text []uint16) ([]uint16, error) {
	out := make([]uint16, 0, len(text))
	readByte := func(i int) (int, bool) {
		if i+2 >= len(text) || text[i] != '%' {
			return 0, false
		}
		h, l := hexVal(text[i+1]), hexVal(text[i+2])
		if h < 0 || l < 0 {
			return 0, false
		}
		return h<<4 | l, true
	}
	for i := 0; i < len(text); {
		if text[i] != '%' {
			out = append(out, text[i])
			i++
			continue
		}
		b0, ok := readByte(i)
		if !ok {
			return nil, errMalformed
		}
		if b0 < 0x80 {
			if strings.IndexByte(";/?:@&=+$,#", byte(b0)) >= 0 {
				out = append(out, text[i:i+3]...)
			} else {
				out = append(out, uint16(b0))
			}
			i += 3
			continue
		}
		var n int
		switch {
		case b0&0xE0 == 0xC0:
			n = 2
		case b0&0xF0 == 0xE0:
			n = 3
		case b0&0xF8 == 0xF0:
			n = 4
		default:
			return nil, errMalformed
		}
		bytes := []byte{byte(b0)}
		for k := 1; k < n; k++ {
			bk, ok := readByte(i + 3*k)
			if !ok || bk&0xC0 != 0x80 {
				return nil, errMalformed
			}
			bytes = append(bytes, byte(bk))
		}
		r, size := utf8.DecodeRune(bytes)
		if r == utf8.RuneError || size != n {
			return nil, errMalformed
		}
		if r > 0xFFFF {
			r1, r2 := utf16.EncodeRune(r)
			out = append(out, uint16(r1), uint16(r2))
		} else {
			out = append(out, uint16(r))
		}
		i += 3 * n
	}
	return out, nil
}
