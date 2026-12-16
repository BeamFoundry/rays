package utils

import (
	"encoding"
	"reflect"
	"strconv"
	"time"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

const ConversionErrorName = "ConvertionError"

func pointerTo(t reflect.Type) reflect.Type {
	if t.Kind() != reflect.Pointer {
		return reflect.PointerTo(t)
	}
	return t
}

// ConvertFromString converts a string value into target type t, handling time.Duration,
// []byte, encoding.TextUnmarshaler, strings, booleans, and numeric types.
func ConvertFromString(val string, t reflect.Type) (reflect.Value, Error) {
	if t == reflect.TypeFor[time.Duration]() {
		d, err := time.ParseDuration(val)
		if err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		return reflect.ValueOf(d), nil
	}
	if t == reflect.TypeFor[[]byte]() {
		return reflect.ValueOf([]byte(val)), nil
	}
	elemType := pointerTo(t).Elem()
	target := reflect.New(elemType)
	if unmarshaler, ok := target.Interface().(encoding.TextUnmarshaler); ok {
		if elemType.Kind() == reflect.Map {
			target.Elem().Set(reflect.MakeMap(elemType))
		}
		if err := unmarshaler.UnmarshalText([]byte(val)); err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		if t.Kind() == reflect.Pointer {
			return target, nil
		}
		return target.Elem(), nil
	}
	if t.Kind() == reflect.String {
		return reflect.ValueOf(val).Convert(t), nil
	}
	if t.Kind() == reflect.Bool {
		b, err := strconv.ParseBool(val)
		if err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		return reflect.ValueOf(b).Convert(t), nil
	}
	return convertStringToNumeric(val, t)
}

func convertStringToNumeric(val string, t reflect.Type) (reflect.Value, Error) {
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		integer, err := strconv.ParseInt(val, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		return reflect.ValueOf(integer).Convert(t), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		integer, err := strconv.ParseUint(val, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		return reflect.ValueOf(integer).Convert(t), nil
	case reflect.Float32, reflect.Float64:
		floatVal, err := strconv.ParseFloat(val, t.Bits())
		if err != nil {
			return reflect.Value{}, NewErrorFrom(err)
		}
		return reflect.ValueOf(floatVal).Convert(t), nil
	default:
		return reflect.Value{}, NewError(ConversionErrorName, "Unable to convert from string")
	}
}
