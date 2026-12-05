package jsonfile_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"time"
)

// filler sets every exported field of a value, so its JSON holds every key
// its type can write: a pointer gets a value, a slice one element, a map one
// entry keyed "*" (a map's keys are data, so the shape collapses them), a
// json.RawMessage an empty object. Scalars take the next value of a counter
// ("s1", 2, 3.5, true), so no two fields hold the same value and a load that
// swaps two of them shows. The samples under testdata/state-samples were made
// by this same fill at their release's tag.
type filler struct{ n int }

var (
	timeType = reflect.TypeOf(time.Time{})
	rawType  = reflect.TypeOf(json.RawMessage(nil))
)

func (f *filler) fill(v reflect.Value, depth int) {
	if depth > 10 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		f.fill(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Struct:
		if v.Type() == timeType {
			f.n++
			v.Set(reflect.ValueOf(time.Date(2026, 11, 1, 12, 0, f.n%60, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				f.fill(v.Field(i), depth+1)
			}
		}
	case reflect.Slice:
		if v.Type() == rawType {
			v.SetBytes([]byte(`{}`))
			return
		}
		s := reflect.MakeSlice(v.Type(), 1, 1)
		f.fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			f.fill(v.Index(i), depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		if k.Kind() == reflect.String {
			k.SetString("*")
		} else {
			f.fill(k, depth+1)
		}
		e := reflect.New(v.Type().Elem()).Elem()
		f.fill(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.String:
		f.n++
		v.SetString(fmt.Sprintf("s%d", f.n))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.n++
		v.SetInt(int64(f.n))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f.n++
		v.SetUint(uint64(f.n))
	case reflect.Float32, reflect.Float64:
		f.n++
		v.SetFloat(float64(f.n) + 0.5)
	}
}

// filled is a fully populated value of the type ptr points to, as JSON.
func filled(ptr any) ([]byte, error) {
	(&filler{}).fill(reflect.ValueOf(ptr).Elem(), 0)
	return json.MarshalIndent(ptr, "", "  ")
}
