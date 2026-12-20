package jsondiffpatch

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Object is a JSON object that keeps its keys in order, as a JavaScript object
// does. ParseJSON reads objects into it, deltas use it for changes inside
// objects and arrays, and MarshalJSON writes it with integer-like keys first,
// like JSON.stringify. Plain map[string]any values work everywhere too; their
// keys are taken in sorted order.
type Object struct {
	keys   []string
	values map[string]any
}

// NewObject makes an Object from key, value pairs: NewObject("a", 1, "b", 2).
func NewObject(pairs ...any) *Object {
	o := &Object{values: map[string]any{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(fmt.Sprint(pairs[i]), pairs[i+1])
	}
	return o
}

// Get returns the value for key and whether it is there.
func (o *Object) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.values[key]
	return v, ok
}

// Set adds or replaces a key. A new key goes last.
func (o *Object) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Delete removes a key.
func (o *Object) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in JavaScript's order: integer-like keys first, in
// ascending order, then the others in the order they were added.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return jsKeyOrder(o.keys)
}

// Len returns the number of keys.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Map returns the keys and values as a map (not a copy of nested values).
func (o *Object) Map() map[string]any {
	m := make(map[string]any, o.Len())
	for _, k := range o.keys {
		m[k] = o.values[k]
	}
	return m
}

// MarshalJSON writes the object as JSON.stringify would.
func (o *Object) MarshalJSON() ([]byte, error) { return Marshal(o) }

// UnmarshalJSON reads a JSON object, keeping its key order.
func (o *Object) UnmarshalJSON(data []byte) error {
	v, err := parseJSON(data)
	if err != nil {
		return err
	}
	obj, ok := v.(*Object)
	if !ok {
		return fmt.Errorf("jsondiffpatch: JSON %s is not an object", truncate(string(data)))
	}
	*o = *obj
	return nil
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// ParseJSON reads JSON the way JSON.parse does: objects become *Object (in
// their order), arrays []any, numbers float64, strings string, true and false
// bool, null nil.
func ParseJSON(data []byte) (any, error) { return parseJSON(data) }

// Marshal writes a value as JavaScript's JSON.stringify does: object keys in
// JavaScript order, numbers in JavaScript form (1e+21, 0.000001), and the same
// string escapes. It takes what ParseJSON returns, deltas, map[string]any
// (keys sorted, integer-like first), slices, Go numbers and time.Time (as
// Date.toJSON writes it).
func Marshal(v any) ([]byte, error) {
	var b strings.Builder
	if err := writeJSON(&b, v, 0); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

func writeJSON(b *strings.Builder, v any, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("jsondiffpatch: value nested too deeply (or a cycle)")
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
		return nil
	case bool:
		b.WriteString(strconv.FormatBool(x))
		return nil
	case string:
		writeString(b, x)
		return nil
	case json.RawMessage:
		b.Write(x)
		return nil
	case Operation:
		return writeJSON(b, x.object(), depth)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return err
		}
		b.WriteString(formatNumber(f))
		return nil
	case time.Time:
		if x.Year() < 0 || x.Year() > 9999 {
			b.WriteString("null")
			return nil
		}
		writeString(b, x.UTC().Format("2006-01-02T15:04:05.000Z"))
		return nil
	case []any:
		b.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, item, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	}
	if f, ok := number(v); ok {
		b.WriteString(formatNumber(f))
		return nil
	}
	if obj, ok := asObject(v); ok {
		b.WriteByte('{')
		for i, k := range obj.keys() {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, k)
			b.WriteByte(':')
			item, _ := obj.get(k)
			if err := writeJSON(b, item, depth+1); err != nil {
				return err
			}
		}
		b.WriteByte('}')
		return nil
	}
	if s, ok := asSlice(v); ok {
		return writeJSON(b, s, depth)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("jsondiffpatch: cannot write %T as JSON: %w", v, err)
	}
	b.Write(data)
	return nil
}

// ---------------------------------------------------------------- kinds

type kind int

const (
	kindNull kind = iota
	kindBool
	kindNumber
	kindString
	kindArray
	kindObject
	kindDate
	kindOther
)

// number returns the value of any Go number type (and json.Number).
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func kindOf(v any) kind {
	switch x := v.(type) {
	case nil:
		return kindNull
	case bool:
		return kindBool
	case string:
		return kindString
	case []any:
		return kindArray
	case *Object:
		if x == nil {
			return kindNull
		}
		return kindObject
	case map[string]any:
		if x == nil {
			return kindNull
		}
		return kindObject
	case time.Time:
		return kindDate
	}
	if _, ok := number(v); ok {
		return kindNumber
	}
	if _, ok := asSlice(v); ok {
		return kindArray
	}
	return kindOther
}

// typeOf is JavaScript's typeof for the kinds (arrays, dates and objects are
// "object"; null is handled by the callers).
func typeOf(k kind) string {
	switch k {
	case kindNull:
		return "null"
	case kindBool:
		return "boolean"
	case kindNumber:
		return "number"
	case kindString:
		return "string"
	}
	return "object"
}

// asSlice turns other slice types ([]string, []map[string]any, ...) into []any.
func asSlice(v any) ([]any, bool) {
	if s, ok := v.([]any); ok {
		return s, true
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() != reflect.Slice || rv.Type().Elem().Kind() == reflect.Uint8 {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// strictEqual is JavaScript's ===: primitives by value, objects and arrays by
// identity.
func strictEqual(a, b any) bool {
	ka, kb := kindOf(a), kindOf(b)
	if ka <= kindString || kb <= kindString {
		if ka != kb {
			return false
		}
		switch ka {
		case kindNull:
			return true
		case kindBool:
			return a.(bool) == b.(bool)
		case kindString:
			return a.(string) == b.(string)
		}
		fa, _ := number(a)
		fb, _ := number(b)
		return fa == fb
	}
	if ka != kb {
		return false
	}
	switch x := a.(type) {
	case *Object:
		y, ok := b.(*Object)
		return ok && x == y
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && reflect.ValueOf(x).UnsafePointer() == reflect.ValueOf(y).UnsafePointer()
	case []any:
		y, ok := b.([]any)
		return ok && len(x) > 0 && len(x) == len(y) && &x[0] == &y[0]
	}
	return false
}

// ---------------------------------------------------------------- objects

// objView is an object of either representation.
type objView interface {
	keys() []string
	get(key string) (any, bool)
	set(key string, value any)
	del(key string)
}

type mapView map[string]any

func (m mapView) keys() []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return jsKeyOrder(ks)
}
func (m mapView) get(key string) (any, bool) { v, ok := m[key]; return v, ok }
func (m mapView) set(key string, value any)  { m[key] = value }
func (m mapView) del(key string)             { delete(m, key) }

type orderedView struct{ o *Object }

func (v orderedView) keys() []string             { return v.o.Keys() }
func (v orderedView) get(key string) (any, bool) { return v.o.Get(key) }
func (v orderedView) set(key string, value any)  { v.o.Set(key, value) }
func (v orderedView) del(key string)             { v.o.Delete(key) }

// insertionKeys gives an object's keys in the order its properties were made,
// which is the order a JavaScript for...in loop visits them (after integer-like
// keys).
func asObject(v any) (objView, bool) {
	switch x := v.(type) {
	case *Object:
		if x == nil {
			return nil, false
		}
		return orderedView{x}, true
	case map[string]any:
		if x == nil {
			return nil, false
		}
		return mapView(x), true
	}
	return nil, false
}

func isArrayIndex(key string) bool {
	if key == "" || len(key) > 10 {
		return false
	}
	if key[0] == '0' && key != "0" {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(key, 10, 64)
	return err == nil && n < 4294967295
}

// jsKeyOrder orders keys the way Object.keys does: integer-like keys first,
// ascending, then the rest in their given order.
func jsKeyOrder(keys []string) []string {
	var numeric, other []string
	for _, k := range keys {
		if isArrayIndex(k) {
			numeric = append(numeric, k)
		} else {
			other = append(other, k)
		}
	}
	if len(numeric) == 0 {
		return append([]string(nil), keys...)
	}
	sort.Slice(numeric, func(i, j int) bool {
		a, _ := strconv.ParseUint(numeric[i], 10, 64)
		b, _ := strconv.ParseUint(numeric[j], 10, 64)
		return a < b
	})
	return append(numeric, other...)
}

// ---------------------------------------------------------------- copies

// Clone returns a deep copy of a JSON-like value: objects (*Object and
// map[string]any), slices and dates are copied, other values are returned as
// they are.
func Clone(v any) any {
	switch x := v.(type) {
	case *Object:
		if x == nil {
			return x
		}
		o := &Object{keys: append([]string(nil), x.keys...), values: make(map[string]any, len(x.values))}
		for k, item := range x.values {
			o.values[k] = Clone(item)
		}
		return o
	case map[string]any:
		if x == nil {
			return x
		}
		m := make(map[string]any, len(x))
		for k, item := range x {
			m[k] = Clone(item)
		}
		return m
	case []any:
		if x == nil {
			return x
		}
		s := make([]any, len(x))
		for i, item := range x {
			s[i] = Clone(item)
		}
		return s
	}
	if s, ok := asSlice(v); ok {
		return Clone(s)
	}
	return v
}

// ---------------------------------------------------------------- text

// jsLength is a string's length in UTF-16 code units (JavaScript's .length).
func jsLength(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// a lone surrogate kept as WTF-8 is 3 bytes and one unit
			if i+2 < len(s) && s[i] == 0xED && s[i+1] >= 0xA0 {
				size = 3
			}
			n++
		case r > 0xFFFF:
			n += 2
		default:
			n++
		}
		i += size
	}
	return n
}

// toUTF16 converts a string (WTF-8 lone surrogates included) to UTF-16 units.
func toUTF16(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if i+2 < len(s) && s[i] == 0xED && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2] >= 0x80 && s[i+2] <= 0xBF {
				out = append(out, uint16(0xD000|int(s[i+1]&0x3F)<<6|int(s[i+2]&0x3F)))
				i += 3
				continue
			}
			out = append(out, 0xFFFD)
			i++
			continue
		}
		if r > 0xFFFF {
			r1, r2 := utf16.EncodeRune(r)
			out = append(out, uint16(r1), uint16(r2))
		} else {
			out = append(out, uint16(r))
		}
		i += size
	}
	return out
}

// fromUTF16 converts UTF-16 units back, keeping lone surrogates as WTF-8.
func fromUTF16(u []uint16) string {
	b := make([]byte, 0, len(u))
	for i := 0; i < len(u); i++ {
		c := rune(u[i])
		if c >= 0xD800 && c <= 0xDBFF && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF {
			b = utf8.AppendRune(b, utf16.DecodeRune(c, rune(u[i+1])))
			i++
			continue
		}
		if c >= 0xD800 && c <= 0xDFFF {
			b = append(b, 0xED, byte(0x80|(c>>6)&0x3F), byte(0x80|c&0x3F))
			continue
		}
		b = utf8.AppendRune(b, c)
	}
	return string(b)
}

func isNaN(v any) bool {
	f, ok := number(v)
	return ok && math.IsNaN(f)
}
