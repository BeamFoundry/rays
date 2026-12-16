package core

import (
	"context"
	"maps"
	"reflect"
	"sync"

	. "github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

// DefaultBeam is the default [Beam] implementation.
//
// As this is a central type in the container architecture, it has been chosen to be
// represented by the unique [Beam] interface, with a complete implementation (this).
//
// You normally won't have to ever create a Beam yourself, and if so you should use the
// [BeamBuilder] which will return a [DefaultBeam].
type DefaultBeam struct {
	attributes map[string]string
	rType      reflect.Type
	aType      reflect.Type
	foundry    func(context.Context) (any, Error)
	scope      BeamScope
}

var _ Beam = &DefaultBeam{}

// Attributes implements [Beam].
func (this *DefaultBeam) Attributes() map[string]string {
	return this.attributes
}

// Type() implements [Beam.Type].
func (this *DefaultBeam) Type() reflect.Type {
	return this.rType
}

// AnnotatedType() implements [Beam.AnnotatedType]
func (this *DefaultBeam) AnnotatedType() reflect.Type {
	if this.aType != nil {
		return this.aType
	}
	return this.rType
}

// Foundry() implements [Beam.Foundry].
func (this *DefaultBeam) Foundry() func(context.Context) (any, Error) {
	return this.foundry
}

// Scope() implements [Beam.Scope].
func (this *DefaultBeam) Scope() BeamScope {
	return this.scope
}

// BeamBuilder represents a struct used to create a new [Beam].
type BeamBuilder struct {
	beam     *DefaultBeam
	instance any
}

type beamAttributeEvaluatorIndex struct {
	evaluators map[reflect.Type][]reflect.Type
}

var (
	attributeEvaluatorsOnce sync.Once
	attributeEvaluators     *beamAttributeEvaluatorIndex
)

func getBeamAttributeEvaluatorIndex() *beamAttributeEvaluatorIndex {
	attributeEvaluatorsOnce.Do(func() {
		attributeEvaluators = buildBeamAttributeEvaluatorIndex(
			DefaultTypeCache.FindTypesImplementing[BeamAttributeEvaluator](),
		)
	})
	return attributeEvaluators
}

func buildBeamAttributeEvaluatorIndex(evalTypes []reflect.Type) *beamAttributeEvaluatorIndex {
	idx := &beamAttributeEvaluatorIndex{
		evaluators: map[reflect.Type][]reflect.Type{},
	}
	baseAttrType := reflect.TypeFor[BeamAttribute]()
	for _, evalType := range evalTypes {
		fields := DefaultTypeCache.FindFieldsForInterface[BeamAttribute](evalType)
		if len(fields) != 1 || fields[0].Type == baseAttrType {
			continue
		}
		attrType := fields[0].Type
		idx.evaluators[attrType] = append(idx.evaluators[attrType], evalType)
	}
	return idx
}

func (this *beamAttributeEvaluatorIndex) lookup(attrType reflect.Type) (BeamAttributeEvaluator, bool, Error) {
	evalTypes := this.evaluators[attrType]
	if len(evalTypes) == 0 {
		return nil, false, nil
	}
	if len(evalTypes) > 1 {
		return nil, false, NewError(
			"DuplicateBeamAttributeEvaluator",
			"Multiple BeamAttributeEvaluator implementations found for attribute",
			"attribute", attrType.String(),
			"evaluators", len(evalTypes),
		)
	}
	return reflect.New(evalTypes[0].Elem()).Interface().(BeamAttributeEvaluator), true, nil
}

func (this *beamAttributeEvaluatorIndex) directParent(attrType reflect.Type) (reflect.Type, Error) {
	var ancestors []reflect.Type
	for candidate := range this.evaluators {
		if candidate != attrType && attrType.Implements(candidate) && !candidate.Implements(attrType) {
			ancestors = append(ancestors, candidate)
		}
	}

	var direct []reflect.Type
	for _, a := range ancestors {
		isDirect := true
		for _, b := range ancestors {
			if b != a && b.Implements(a) {
				isDirect = false
				break
			}
		}
		if isDirect {
			direct = append(direct, a)
		}
	}

	if len(direct) == 0 {
		return nil, NewError(
			"InvalidDerivedBeamAttribute",
			"DerivedBeamAttributeEvaluator has no parent BeamAttribute",
			"attribute", attrType.String(),
		)
	}
	if len(direct) > 1 {
		return nil, NewError(
			"AmbiguousParentBeamAttribute",
			"DerivedBeamAttributeEvaluator has multiple direct parent BeamAttributes",
			"attribute", attrType.String(),
			"parents", len(direct),
		)
	}
	return direct[0], nil
}

func checkConflictingAttributeFields(fields []reflect.StructField) Error {
	for i := range fields {
		for j := i + 1; j < len(fields); j++ {
			if fields[i].Type.Implements(fields[j].Type) || fields[j].Type.Implements(fields[i].Type) {
				return NewError(
					"BeamAttributeConflict",
					"Conflicting BeamAttribute annotations embedded on Beam",
					"first", fields[i].Type.String(),
					"second", fields[j].Type.String(),
				)
			}
		}
	}
	return nil
}

// NewBeamBuilder() will return a new [BeamBuilder].
//
// Its argument may be :
//
//  1. A pointer or nil-pointer to a struct.
//
//  2. An interface.
//
//  3. A [reflect.Type] of one of those.
//
// If this is a non-nil pointer to a struct and this beam happen to be a
// Singleton [Beam], this pointer will be returned, which can be useful
// when used in testing.
func NewBeamBuilder(ptr any) (*BeamBuilder, Error) {
	var reflectType reflect.Type
	var instance any
	if rt, ok := ptr.(reflect.Type); ok {
		reflectType = rt
		instance = nil
	} else {
		reflectType = reflect.TypeOf(ptr)
		instance = ptr
	}

	builder := &BeamBuilder{
		beam: &DefaultBeam{
			attributes: map[string]string{},
			rType:      reflectType,
			aType:      nil,
			scope:      BeamScope{}.New().SINGLETON,
			foundry:    nil,
		},
		instance: instance,
	}

	if reflectType.Kind() == reflect.Interface {
		return builder, nil
	}
	if reflectType.Kind() != reflect.Pointer || reflectType.Elem().Kind() != reflect.Struct {
		return nil, NewError("InvalidType", "Bean must be a pointer to a struct")
	}

	builder.beam.attributes["Qualifier"] = Uncapitalize(reflectType.Elem().Name())

	if DefaultTypeCache.HasAnnotation[Prototype](reflectType) {
		builder.beam.scope = BeamScope{}.New().PROTOTYPE
	} else if vals, err := DefaultTypeCache.Parse[BeamScopeAnnotation](reflectType); err != nil {
		return nil, err
	} else if vals.Present() {
		if vals.GetOrDefault("Name", "") == "Prototype" {
			builder.beam.scope = BeamScope{}.New().PROTOTYPE
		}
	}

	// Keep support for testing manually registering struct pointer.
	if _, ok := ptr.(reflect.Type); !ok {
		p := ptr
		if reflect.ValueOf(ptr).IsNil() {
			p = builder.createInstance()
		}

		foundry := func(context.Context) (any, Error) {
			if builder.beam.scope == (BeamScope{}.New().PROTOTYPE) {
				return reflect.New(reflectType.Elem()).Interface(), nil
			}
			return p, nil
		}

		builder.WithFoundry(foundry)
	}

	return builder, nil
}

// WithAnnotatedType() let you specify another type to look for annotations.
func (this *BeamBuilder) WithAnnotatedType(aType reflect.Type) *BeamBuilder {
	this.beam.aType = aType
	return this
}

// WithQualifier() let you give a name to this [Beam], which can be used when injecting.
func (this *BeamBuilder) WithQualifier(qualifier string) *BeamBuilder {
	this.beam.attributes["Qualifier"] = qualifier
	return this
}

// WithFoundry() let you specify a function to be used to instantiate a new instance of this Beam.
func (this *BeamBuilder) WithFoundry(foundry func(context.Context) (any, Error)) *BeamBuilder {
	this.beam.foundry = foundry
	return this
}

// WithScope() let you specify a scope for this [Beam]
func (this *BeamBuilder) WithScope(scope BeamScope) *BeamBuilder {
	this.beam.scope = scope
	return this
}

func (this *BeamBuilder) createInstance() any {
	rt := this.beam.rType
	v := reflect.New(rt.Elem())

	if mt, ok := rt.MethodByName("New"); ok {
		if mt.Type.NumIn() == 1 && mt.Type.NumOut() == 1 && mt.Type.Out(0) == rt {
			v = v.Method(mt.Index).Call([]reflect.Value{})[0]
		}
	}

	return v.Interface()
}

func (this *BeamBuilder) evaluateAttributes(reflectType reflect.Type) Error {
	fields := DefaultTypeCache.FindFieldsForInterface[BeamAttribute](reflectType)
	if len(fields) == 0 {
		return nil
	}

	if err := checkConflictingAttributeFields(fields); err != nil {
		return err
	}

	idx := getBeamAttributeEvaluatorIndex()
	origAttrs := maps.Clone(this.beam.attributes)
	written := map[string]reflect.Type{}

	record := func(key, value string, source reflect.Type) Error {
		if prev, exists := written[key]; exists {
			return NewError(
				"BeamAttributeConflict",
				"Conflicting BeamAttribute values for the same attribute key",
				"attribute", key,
				"first", prev.String(),
				"second", source.String(),
			)
		}
		written[key] = source
		this.beam.attributes[key] = value
		return nil
	}

	for i := range fields {
		if err := this.applyAttributeField(fields[i].Type, idx, record); err != nil {
			this.beam.attributes = origAttrs
			return err
		}
	}
	return nil
}

func (this *BeamBuilder) applyAttributeField(
	fieldType reflect.Type,
	idx *beamAttributeEvaluatorIndex,
	record func(key, value string, source reflect.Type) Error,
) Error {
	eval, ok, err := idx.lookup(fieldType)
	if err != nil || !ok {
		return err
	}

	curType := fieldType
	curEval := eval
	value, err := eval.EvaluateBeamAttribute(this.beam)
	if err != nil {
		return err
	}

	for {
		if value != "" {
			if err := record(curType.Name(), value, fieldType); err != nil {
				return err
			}
		}

		derivedEval, isDerived := curEval.(DerivedBeamAttributeEvaluator)
		if !isDerived {
			return nil
		}

		parentType, err := idx.directParent(curType)
		if err != nil {
			return err
		}
		parentValue, err := derivedEval.EvaluateParentBeamAttribute(this.beam)
		if err != nil {
			return err
		}
		if parentValue == "" {
			return NewError(
				"EmptyParentBeamAttribute",
				"DerivedBeamAttributeEvaluator returned an empty parent attribute value",
				"attribute", curType.String(),
				"parent", parentType.String(),
			)
		}

		parentEval, _, err := idx.lookup(parentType)
		if err != nil {
			return err
		}
		curType = parentType
		curEval = parentEval
		value = parentValue
	}
}

// Build() will finally return a [Beam].
func (this *BeamBuilder) Build() (Beam, Error) {
	if err := this.evaluateAttributes(this.beam.AnnotatedType()); err != nil {
		return nil, err
	}

	if this.beam.foundry != nil {
		return this.beam, nil
	}

	if this.beam.scope == (BeamScope{}.New().PROTOTYPE) {
		this.beam.foundry = func(context.Context) (any, Error) { return this.createInstance(), nil }
	} else {
		if this.instance == nil {
			this.instance = this.createInstance()
		}
		this.beam.foundry = func(context.Context) (any, Error) { return this.instance, nil }
	}

	return this.beam, nil
}
