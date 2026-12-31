package domain

import (
	"reflect"
	"strings"
)

// Detached returns a copy of ev that shares no memory with the record it was
// made from, and about how many bytes it takes. A title that is a part of a
// text of 40 MiB keeps all of it alive, so events that are held until others
// have come are held detached.
func (ev Event) Detached() (copied Event, size int) {
	v, n := detach(reflect.ValueOf(ev))
	copied, _ = v.Interface().(Event)
	return copied, n + int(v.Type().Size())
}

// detach copies v and what it refers to, and counts the bytes of the latter.
// Unexported fields (of time.Time) are copied as they are.
func detach(v reflect.Value) (copied reflect.Value, size int) {
	switch v.Kind() { //nolint:exhaustive // the other kinds refer to nothing
	case reflect.String:
		c := reflect.New(v.Type()).Elem()
		c.SetString(strings.Clone(v.String()))
		return c, v.Len()
	case reflect.Interface, reflect.Pointer:
		return detachReference(v)
	case reflect.Slice:
		return detachSlice(v)
	case reflect.Map:
		return detachMap(v)
	case reflect.Struct:
		c, n := reflect.New(v.Type()).Elem(), 0
		c.Set(v)
		for i := range c.NumField() {
			if f := c.Field(i); f.CanSet() {
				field, m := detach(f)
				f.Set(field)
				n += m
			}
		}
		return c, n
	default:
		return v, 0
	}
}

func detachReference(v reflect.Value) (copied reflect.Value, size int) {
	if v.IsNil() {
		return v, 0
	}
	e, n := detach(v.Elem())
	n += int(e.Type().Size())
	if v.Kind() == reflect.Interface {
		return e, n
	}
	c := reflect.New(e.Type())
	c.Elem().Set(e)
	return c.Convert(v.Type()), n
}

func detachSlice(v reflect.Value) (copied reflect.Value, size int) {
	if v.IsNil() {
		return v, 0
	}
	c := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
	n := v.Len() * int(v.Type().Elem().Size())
	if v.Type().Elem().Kind() == reflect.Uint8 {
		reflect.Copy(c, v)
		return c, n
	}
	for i := range v.Len() {
		e, m := detach(v.Index(i))
		c.Index(i).Set(e)
		n += m
	}
	return c, n
}

// A map takes 48 bytes and has room for eight entries at least, and for more
// than it holds.
func detachMap(v reflect.Value) (copied reflect.Value, size int) {
	if v.IsNil() {
		return v, 0
	}
	c, n := reflect.MakeMapWithSize(v.Type(), v.Len()), 48
	if v.Len() > 0 {
		entry := int(v.Type().Key().Size()+v.Type().Elem().Size()) + 1
		n += max(8, v.Len()*3/2) * entry
	}
	for it := v.MapRange(); it.Next(); {
		key, k := detach(it.Key())
		e, m := detach(it.Value())
		c.SetMapIndex(key, e)
		n += k + m
	}
	return c, n
}
