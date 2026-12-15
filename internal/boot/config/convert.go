package config

import (
	"encoding"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	. "github.com/BeamFoundry/rays/pkg/lang"
)

const conversionErrorName = "ConvertionError"

// convert converts a source value of any type into a reflect.Value matching target type t.
// It supports direct assignment, time.Duration strings, []byte, encoding.TextUnmarshaler,
// boolean conversions, and numeric string parsing and formatting.
func (this *Config) convert(value any, t reflect.Type) (reflect.Value, Error) {
	if value == nil {
		if t.Kind() == reflect.Pointer {
			return reflect.Zero(t), nil
		}
		return reflect.Value{}, NewError("NilError", "Unable to convert pointer")
	}
	if reflect.TypeOf(value).AssignableTo(t) {
		return reflect.ValueOf(value), nil
	}
	if reflect.TypeOf(value).Kind() == reflect.String {
		return this.convertFromString(reflect.ValueOf(value).String(), t)
	}
	if t.Kind() == reflect.String {
		return this.convertToString(value, t)
	}
	return reflect.Value{}, NewError(conversionErrorName, "Not a valid Type Conversion")
}

// pointerTo returns t if it is already a pointer type, or reflect.PointerTo(t) otherwise.
func (this *Config) pointerTo(t reflect.Type) reflect.Type {
	if t.Kind() != reflect.Pointer {
		return reflect.PointerTo(t)
	}
	return t
}

// convertFromString converts a string value into target type t, handling time.Duration,
// []byte, encoding.TextUnmarshaler, booleans, and numeric types.
func (this *Config) convertFromString(val string, t reflect.Type) (reflect.Value, Error) {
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
	elemType := this.pointerTo(t).Elem()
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
	return this.convertStringToNumeric(val, t)
}

// convertStringToNumeric parses a numeric string into a reflect.Value of target integer or float type t.
func (this *Config) convertStringToNumeric(val string, t reflect.Type) (reflect.Value, Error) {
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
		return reflect.Value{}, NewError(conversionErrorName, "Unable to convert from string")
	}
}

// convertToString formats a boolean or numeric value into a reflect.Value of string-kind type t.
func (this *Config) convertToString(value any, t reflect.Type) (reflect.Value, Error) {
	v := reflect.ValueOf(value)
	var str string
	switch v.Kind() {
	case reflect.Bool:
		str = strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		str = strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		str = strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32:
		str = strconv.FormatFloat(v.Float(), 'g', -1, 32)
	case reflect.Float64:
		str = strconv.FormatFloat(v.Float(), 'g', -1, 64)
	default:
		return reflect.Value{}, NewError(conversionErrorName, "Unable to convert to string")
	}
	if this.pointerTo(t).Implements(textUnmarshalerType) {
		return this.convertFromString(str, t)
	}
	return reflect.ValueOf(str).Convert(t), nil
}

// convertValue converts elem into target type rt for unmarshaling, handling pointer wrapping
// and falling back to bounds-checked reflect.Value.Convert for compatible numeric and defined types.
func (this *Config) convertValue(elem any, rt reflect.Type) (reflect.Value, Error) {
	var value reflect.Value
	t := rt

	if t.Kind() == reflect.Pointer {
		if elem == nil {
			return reflect.Zero(rt), nil
		}
		t = t.Elem()
	}

	val, err := this.convert(elem, t)
	if err != nil {
		if err.Name() != conversionErrorName || err.Message() != "Not a valid Type Conversion" {
			return value, err
		}

		v := reflect.ValueOf(elem)
		if !v.IsValid() || !v.CanConvert(t) {
			return value, NewError(conversionErrorName, fmt.Sprintf("cannot convert value of type %T to %v", elem, t))
		}

		if err := this.checkNumericRange(v, t); err != nil {
			return value, err
		}

		val = v.Convert(t)
	}
	if rt.Kind() == reflect.Pointer {
		v := reflect.New(t)
		v.Elem().Set(val)
		return v, nil
	}
	return val, nil
}

// checkNumericRange validates that a numeric value v can be represented within the bounds of target type t.
func (this *Config) checkNumericRange(v reflect.Value, t reflect.Type) Error {
	vKind := v.Kind()
	tKind := t.Kind()

	switch {
	case this.isSignedInt(tKind):
		return this.checkSignedTargetRange(v, vKind, t, tKind)
	case this.isUnsignedInt(tKind):
		return this.checkUnsignedTargetRange(v, vKind, t, tKind)
	case this.isFloat(tKind):
		return this.checkFloatTargetRange(v, vKind, tKind)
	default:
		return nil
	}
}

func (this *Config) isSignedInt(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Int64
}

func (this *Config) isUnsignedInt(k reflect.Kind) bool {
	return k >= reflect.Uint && k <= reflect.Uintptr
}

func (this *Config) isFloat(k reflect.Kind) bool {
	return k == reflect.Float32 || k == reflect.Float64
}

func (this *Config) checkSignedTargetRange(v reflect.Value, vKind reflect.Kind, t reflect.Type, tKind reflect.Kind) Error {
	var minInt64, maxInt64 int64
	switch tKind {
	case reflect.Int8:
		minInt64, maxInt64 = math.MinInt8, math.MaxInt8
	case reflect.Int16:
		minInt64, maxInt64 = math.MinInt16, math.MaxInt16
	case reflect.Int32:
		minInt64, maxInt64 = math.MinInt32, math.MaxInt32
	case reflect.Int64:
		minInt64, maxInt64 = math.MinInt64, math.MaxInt64
	default:
		minInt64, maxInt64 = math.MinInt, math.MaxInt
	}

	if this.isSignedInt(vKind) {
		val := v.Int()
		if val < minInt64 || val > maxInt64 {
			return NewError(conversionErrorName, fmt.Sprintf("integer value %d out of range for target type %v", val, t))
		}
	}
	if this.isUnsignedInt(vKind) {
		val := v.Uint()
		if maxInt64 < 0 || val > uint64(maxInt64) {
			return NewError(conversionErrorName, fmt.Sprintf("unsigned integer value %d out of range for signed target type %v", val, t))
		}
	}
	if this.isFloat(vKind) {
		val := v.Float()
		if math.IsNaN(val) {
			return NewError(conversionErrorName, fmt.Sprintf("float value %g out of range for target type %v", val, t))
		}
		if val < float64(minInt64) || (maxInt64 == math.MaxInt64 && val >= float64(maxInt64)) || (maxInt64 < math.MaxInt64 && val > float64(maxInt64)) {
			return NewError(conversionErrorName, fmt.Sprintf("float value %g out of range for target type %v", val, t))
		}
	}
	return nil
}

func (this *Config) checkUnsignedTargetRange(v reflect.Value, vKind reflect.Kind, t reflect.Type, tKind reflect.Kind) Error {
	var maxUint64 uint64
	switch tKind {
	case reflect.Uint8:
		maxUint64 = math.MaxUint8
	case reflect.Uint16:
		maxUint64 = math.MaxUint16
	case reflect.Uint32:
		maxUint64 = math.MaxUint32
	case reflect.Uint64:
		maxUint64 = math.MaxUint64
	default:
		maxUint64 = math.MaxUint
	}

	if this.isSignedInt(vKind) {
		val := v.Int()
		if val < 0 {
			return NewError(conversionErrorName, fmt.Sprintf("negative integer value %d cannot be converted to unsigned target type %v", val, t))
		}
		if uint64(val) > maxUint64 {
			return NewError(conversionErrorName, fmt.Sprintf("integer value %d out of range for unsigned target type %v", val, t))
		}
	}
	if this.isUnsignedInt(vKind) {
		val := v.Uint()
		if val > maxUint64 {
			return NewError(conversionErrorName, fmt.Sprintf("unsigned integer value %d out of range for unsigned target type %v", val, t))
		}
	}
	if this.isFloat(vKind) {
		val := v.Float()
		if math.IsNaN(val) {
			return NewError(conversionErrorName, fmt.Sprintf("float value %g out of range for unsigned target type %v", val, t))
		}
		if val < 0 || (maxUint64 == math.MaxUint64 && val >= float64(maxUint64)) || (maxUint64 < math.MaxUint64 && val > float64(maxUint64)) {
			return NewError(conversionErrorName, fmt.Sprintf("float value %g out of range for unsigned target type %v", val, t))
		}
	}
	return nil
}

func (this *Config) checkFloatTargetRange(v reflect.Value, vKind, tKind reflect.Kind) Error {
	if tKind == reflect.Float32 && this.isFloat(vKind) {
		val := v.Float()
		if math.Abs(val) > math.MaxFloat32 {
			return NewError(conversionErrorName, fmt.Sprintf("float value %g overflows float32", val))
		}
	}
	return nil
}
