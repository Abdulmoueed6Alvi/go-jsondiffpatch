// Reads scenarios as JSON on stdin, runs them with jsondiffpatch (JavaScript)
// and prints the results as JSON. Used by compat_test.go.
// jsondiffpatch logs failing contexts with console.log; keep stdout for our JSON.
console.log = (...args) => console.error(...args)
import * as plain from 'jsondiffpatch'
import * as withText from 'jsondiffpatch/with-text-diffs'
import * as jsonpatch from 'jsondiffpatch/formatters/jsonpatch'

const clone = (v) => (v === undefined ? undefined : JSON.parse(JSON.stringify(v)))

function makeOptions (o = {}) {
  const options = {}
  if (o.object_hash_key) {
    const key = o.object_hash_key
    options.objectHash = (obj, index) => (obj && obj[key] != null ? obj[key] : undefined)
  }
  if (o.object_hash_index) options.objectHash = (obj, index) => `$$index:${index}`
  if (o.match_by_position !== undefined) options.matchByPosition = o.match_by_position
  if (o.detect_move !== undefined || o.include_value_on_move !== undefined) {
    options.arrays = { detectMove: o.detect_move !== false, includeValueOnMove: !!o.include_value_on_move }
  }
  if (o.text_diff_min_length) options.textDiff = { minLength: o.text_diff_min_length }
  if (o.exclude) {
    const names = new Set(o.exclude)
    options.propertyFilter = (name) => !names.has(name)
  }
  if (o.omit_removed_values) options.omitRemovedValues = true
  return options
}

const input = JSON.parse(await new Promise((resolve) => {
  let data = ''
  process.stdin.setEncoding('utf8')
  process.stdin.on('data', (chunk) => { data += chunk })
  process.stdin.on('end', () => resolve(data))
}))

const out = input.map((s) => {
  const lib = s.options && s.options.text_diff ? withText : plain
  const dp = lib.create(makeOptions(s.options))
  const res = {}
  // A delta made by the other library, applied here (on its own, so that an
  // error in the steps below does not hide its result).
  if (s.foreign_delta) {
    try { res.foreign_patched = dp.patch(clone(s.left), clone(s.foreign_delta)) ?? null } catch (e) { res.foreign_patch_error = String(e && e.message) }
    if (!(s.options && s.options.omit_removed_values)) {
      try { res.foreign_unpatched = dp.unpatch(clone(s.right), clone(s.foreign_delta)) ?? null } catch (e) { res.foreign_unpatch_error = String(e && e.message) }
    }
  }
  try {
    const delta = dp.diff(clone(s.left), clone(s.right))
    res.delta = delta === undefined ? null : delta
    if (delta !== undefined) {
      if (!(s.options && s.options.omit_removed_values)) {
        const rev = dp.reverse(clone(delta))
        res.reverse = rev === undefined ? null : rev
        res.unpatched = dp.unpatch(clone(s.right), clone(delta)) ?? null
      }
      res.patched = dp.patch(clone(s.left), clone(delta)) ?? null
      try { res.jsonpatch = jsonpatch.format(clone(delta)) } catch (e) { res.jsonpatch_error = true }
    }
  } catch (e) {
    res.error = String(e && e.message)
  }
  res.delta_json = res.delta === undefined ? null : JSON.stringify(res.delta)
  return res
})
process.stdout.write(JSON.stringify(out))
