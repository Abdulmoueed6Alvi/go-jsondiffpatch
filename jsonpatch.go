package jsondiffpatch

import (
	"errors"
	"sort"
	"strconv"
	"strings"
)

// Operation is one JSON Patch (RFC 6902) operation: "add", "remove",
// "replace" or "move".
type Operation struct {
	Op    string
	From  string // for "move"
	Path  string
	Value any // for "add" and "replace"
}

// MarshalJSON writes the operation with its keys in jsondiffpatch's order.
func (op Operation) MarshalJSON() ([]byte, error) { return Marshal(op.object()) }

func (op Operation) object() *Object {
	o := NewObject("op", op.Op)
	if op.Op == "move" {
		o.Set("from", op.From)
	}
	o.Set("path", op.Path)
	if op.Op == "add" || op.Op == "replace" {
		o.Set("value", op.Value)
	}
	return o
}

// ErrTextDiffInJSONPatch is returned by JSONPatch for deltas with text diffs,
// which JSON Patch cannot express.
var ErrTextDiffInJSONPatch = errors.New("jsondiffpatch: JSONPatch (RFC 6902) doesn't support text diffs, disable the TextDiff option")

// escapePointer escapes a property name for a JSON Pointer (~ to ~0, / to ~1).
func escapePointer(name string) string {
	if !strings.ContainsAny(name, "/~") {
		return name
	}
	return strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
}

// JSONPatch converts a delta into JSON Patch operations, the same ones
// jsondiffpatch's jsonpatch formatter gives.
func JSONPatch(delta Delta) ([]Operation, error) {
	ops := []Operation{}
	type frame struct {
		path  string
		delta any
	}
	stack := []frame{{"", delta}}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !truthy(cur.delta) {
			break
		}
		path := cur.path
		if d, ok := cur.delta.([]any); ok {
			if len(d) == 1 {
				ops = append(ops, Operation{Op: "add", Path: path, Value: d[0]})
			}
			if len(d) == 2 {
				ops = append(ops, Operation{Op: "replace", Path: path, Value: d[1]})
			}
			if len(d) > 2 && isNumber(d[2], 0) {
				ops = append(ops, Operation{Op: "remove", Path: path})
			}
			if len(d) > 2 && isNumber(d[2], textDiff) {
				return nil, ErrTextDiffInJSONPatch
			}
			continue
		}
		obj, ok := asObject(cur.delta)
		if !ok {
			continue
		}
		if t, _ := obj.get("_t"); t != "a" {
			keys := obj.keys()
			for i := len(keys) - 1; i >= 0; i-- {
				v, _ := obj.get(keys[i])
				stack = append(stack, frame{path + "/" + escapePointer(keys[i]), v})
			}
			continue
		}
		type move struct{ from, to int }
		type insert struct {
			to    int
			value any
		}
		type update struct {
			to    int
			delta any
		}
		var deletes []int
		var moves []move
		var inserts []insert
		var updates []update
		for _, key := range obj.keys() {
			if key == "_t" {
				continue
			}
			item, _ := obj.get(key)
			leaf, isLeaf := item.([]any)
			if key[0] == '_' {
				index, err := arrayIndex(key[1:])
				if err != nil {
					return nil, err
				}
				if !truthy(item) {
					continue
				}
				if !isLeaf {
					updates = append(updates, update{index, item})
				} else if len(leaf) == 3 {
					if isNumber(leaf[2], arrayMove) {
						to, _ := number(leaf[1])
						moves = append(moves, move{index, int(to)})
					} else if isNumber(leaf[2], 0) {
						deletes = append(deletes, index)
					}
				}
				continue
			}
			index, err := arrayIndex(key)
			if err != nil {
				return nil, err
			}
			if !truthy(item) {
				continue
			}
			switch {
			case !isLeaf:
				updates = append(updates, update{index, item})
			case len(leaf) == 1:
				inserts = append(inserts, insert{index, leaf[0]})
			case len(leaf) == 2:
				updates = append(updates, update{index, item})
			case len(leaf) == 3 && isNumber(leaf[2], arrayMove):
				return nil, ErrTextDiffInJSONPatch
			}
		}
		sort.SliceStable(inserts, func(i, j int) bool { return inserts[i].to < inserts[j].to })
		sort.Sort(sort.Reverse(sort.IntSlice(deletes)))
		for _, index := range deletes {
			ops = append(ops, Operation{Op: "remove", Path: path + "/" + strconv.Itoa(index)})
			for k := range moves {
				if index < moves[k].from {
					moves[k].from--
				}
			}
		}
		if len(moves) > 0 {
			for i := len(inserts) - 1; i >= 0; i-- {
				for k := range moves {
					if inserts[i].to < moves[k].to {
						moves[k].to--
					}
				}
			}
			pending := make([]moveDelta, len(moves))
			for i, m := range moves {
				pending[i] = moveDelta{m.from, m.to}
			}
			seq, err := moveOpsFromPositionDeltas(pending)
			if err != nil {
				return nil, err
			}
			for _, m := range seq {
				ops = append(ops, Operation{Op: "move", From: path + "/" + strconv.Itoa(m.from), Path: path + "/" + strconv.Itoa(m.to)})
			}
		}
		for _, ins := range inserts {
			ops = append(ops, Operation{Op: "add", Path: path + "/" + strconv.Itoa(ins.to), Value: ins.value})
		}
		var nested []frame
		for _, u := range updates {
			if leaf, ok := u.delta.([]any); ok {
				if len(leaf) == 2 {
					ops = append(ops, Operation{Op: "replace", Path: path + "/" + strconv.Itoa(u.to), Value: leaf[1]})
				}
				continue
			}
			nested = append(nested, frame{path + "/" + strconv.Itoa(u.to), u.delta})
		}
		for i := len(nested) - 1; i >= 0; i-- {
			stack = append(stack, nested[i])
		}
	}
	return ops, nil
}

type moveDelta struct{ from, to int }

// moveOpsFromPositionDeltas turns array position changes into single moves
// that, applied one after another, take each item from its old place to its
// new one (jsondiffpatch's moves/delta-to-sequence).
func moveOpsFromPositionDeltas(indexDelta []moveDelta) ([]moveDelta, error) {
	var ops []moveDelta
	pending := append([]moveDelta(nil), indexDelta...)
	extraCount := 0
	for len(pending) > 0 {
		var next moveDelta
		var extra *moveDelta
		var err error
		next, extra, pending, err = pickNextMove(pending)
		if err != nil {
			return nil, err
		}
		if next.from != next.to {
			ops = append(ops, next)
			for i := range pending {
				if next.from == pending[i].from {
					return nil, errors.New("jsondiffpatch: trying to move the same item twice")
				}
				if next.from < pending[i].from {
					pending[i].from--
				}
				if next.to <= pending[i].from {
					pending[i].from++
				}
			}
		}
		if extra != nil {
			extraCount++
			if extraCount > 100 {
				return nil, errors.New("jsondiffpatch: failed to apply all array moves")
			}
			pending = append(pending, *extra)
		}
	}
	return ops, nil
}

func pickNextMove(deltas []moveDelta) (moveDelta, *moveDelta, []moveDelta, error) {
	remove := func(i int) (moveDelta, []moveDelta) {
		m := deltas[i]
		return m, append(deltas[:i:i], deltas[i+1:]...)
	}
	if len(deltas) == 0 {
		return moveDelta{}, nil, deltas, errors.New("jsondiffpatch: no more moves to make")
	}
	if len(deltas) == 1 {
		m, rest := remove(0)
		return m, nil, rest, nil
	}
	leftTo, leftToI := deltas[0], -1
	rightTo, rightToI := deltas[0], -1
	for i, m := range deltas {
		if leftToI < 0 || m.to < leftTo.to {
			leftTo, leftToI = m, i
		}
		if rightToI < 0 || m.to > rightTo.to {
			rightTo, rightToI = m, i
		}
	}
	leftFrom, leftFromI := deltas[0], -1
	rightFrom, rightFromI := deltas[0], -1
	for i, m := range deltas {
		if i != leftToI && (leftFromI < 0 || m.from < leftFrom.from) {
			leftFrom, leftFromI = m, i
		}
		if i != rightToI && (rightFromI < 0 || m.from > rightFrom.from) {
			rightFrom, rightFromI = m, i
		}
	}
	if leftFromI < 0 || leftTo.to < leftFrom.from || (leftTo.to < leftTo.from && leftTo.to == leftFrom.from) {
		m, rest := remove(leftToI)
		return m, nil, rest, nil
	}
	if rightFromI < 0 || rightTo.to > rightFrom.from || (rightTo.to > rightTo.from && rightTo.to == rightFrom.from) {
		m, rest := remove(rightToI)
		return m, nil, rest, nil
	}
	m, rest := remove(leftFromI)
	shift := 0
	for _, o := range rest {
		if o.to < m.to {
			shift--
		}
		if o.from < m.to {
			shift++
		}
	}
	corrected := m.to + shift
	return moveDelta{m.from, corrected}, &moveDelta{corrected, m.to}, rest, nil
}
