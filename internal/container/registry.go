package container

import (
	"context"
	"reflect"
	"sync"

	"github.com/BeamFoundry/rays/internal/services"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type Registry struct {
	beams     map[Beam]*Instance
	parent    map[Beam]Beam
	providers map[reflect.Type]reflect.Type
	lock      sync.RWMutex
}

func NewRegistry() *Registry {
	reg := &Registry{}
	reg.beams = make(map[Beam]*Instance)
	reg.parent = make(map[Beam]Beam)
	reg.providers = make(map[reflect.Type]reflect.Type)
	return reg
}

func (this *Registry) AddBeamFor(ptr any) (Beam, Error) {
	this.lock.Lock()
	defer this.lock.Unlock()
	var reflectType reflect.Type
	if rtype, ok := ptr.(reflect.Type); ok {
		reflectType = rtype
	} else {
		reflectType = reflect.TypeOf(ptr)
	}

	if field := DefaultTypeCache.FindFieldForInterface[Stereotype](reflectType); field != nil {
		if bp, ok := this.providers[field.Type]; ok {
			services.Get().Logger.Trace("Cached provider", "stereotype", field.Type.Name(), "provider", bp)
			if provider, ok := reflect.New(bp.Elem()).Interface().(BeamProvider); ok {
				return this.registerProvider(reflectType, provider)
			}
		}
		if providers := DefaultTypeCache.FindTypesImplementing[BeamProvider](field.Type); len(providers) == 1 {
			if provider, ok := reflect.New(providers[0].Elem()).Interface().(BeamProvider); ok {
				services.Get().Logger.Trace("Found a provider", "stereotype", field.Type.Name(), "provider", providers[0])
				this.providers[field.Type] = providers[0]
				return this.registerProvider(reflectType, provider)
			}
		} else {
			services.Get().Logger.Trace("Provider not found", "type", field.Type.Name(), "reflectType", reflectType, "len", len(providers))
		}
	} else {
		services.Get().Logger.Trace("No stereotype found", "reflectType", reflectType)
	}
	builder, err := NewBeamBuilder(ptr)
	if err != nil {
		err.LogError()
		return nil, err
	}
	beam, err := builder.Build()
	if err != nil {
		err.LogError()
		return nil, err
	}
	if err := this.register(beam); err != nil {
		err.LogError()
		return nil, err
	}
	return beam, nil
}

func (this *Registry) CreateBeam(beam Beam) Error {
	this.lock.RLock()
	defer this.lock.RUnlock()
	if !this.isBeamCreatable(beam) {
		return NewError("InvalidBeamError", "Beam is already created")
	}

	if parent := this.GetBeamParent(beam); parent != nil {
		if this.getBeamDefaultInstance(parent).Status().Compare(InstanceStatus{}.New().INITIALIZED) < 0 {
			return NewError("InvalidBeamError", "Child beam and parent not yet initialized")
		} else if beam.Type() != beam.AnnotatedType() {
			for field := range beam.AnnotatedType().Elem().Fields() {
				services.Get().Logger.Trace("Annotated: Evaluating field to inject", "field.Name", field.Name, "beam", beam.Attributes()[QualifierAttribute])
				// TODO: Add parent type to call (instead of recurse)
				if !this.isFieldInjectable(&field, true) {
					return NewError("InvalidBeamError", "Annotated Beam not injectable", "field.Name", field.Name, "beam", beam.Attributes()[QualifierAttribute])
				}
			}
		}
	}
	instance := this.getBeamDefaultInstance(beam)
	if err := instance.Create(context.Background()); err != nil {
		if err.Name() != "NilPointer" {
			return err
		}

		services.Get().Logger.Debug("Beam instance creation returned a nil pointer, removing beam", "qualifier", beam.Attributes()[QualifierAttribute])
		this.unregisterBeam(beam)
	}
	return nil
}

func (this *Registry) FindBeams(beamType reflect.Type) []Beam {
	this.lock.RLock()
	defer this.lock.RUnlock()
	var beams []Beam
	for _, beam := range this.GetAllBeams() {
		if beam.Type().AssignableTo(beamType) {
			beams = append(beams, beam)
		}
	}
	return beams
}

func (this *Registry) FindBeamsByAttributes(beanType reflect.Type, attributes map[string]string) []Beam {
	var beams []Beam
	for _, beam := range this.FindBeams(beanType) {
		valid := true
		for k, v := range attributes {
			if val, ok := beam.Attributes()[k]; !ok {
				valid = false
			} else if val != v {
				valid = false
			}
		}
		if valid {
			beams = append(beams, beam)
		}
	}
	return beams
}

func (this *Registry) FindBeamsForStructField(field *reflect.StructField) ([]Beam, Error) {
	af := NewAnnotationField(field)
	if af == nil {
		return nil, NewError("InvalidParameter", "Field is not injectable")
	}
	if err := af.Err(); err != nil {
		return nil, err
	}
	if !af.Inject() {
		return nil, NewError("InvalidParameter", "Field is not injectable")
	}
	attributes := af.Attributes()
	options := af.Options()

	var multi bool
	var optional bool
	var many bool
	reflectType := field.Type

	switch field.Type.Kind() {
	case reflect.Struct:
		if Strings(field.Type.String()).HasPrefix("lang.Optional[") {
			if f, ok := reflectType.FieldByName("value"); ok {
				reflectType = f.Type
				optional = true
			}
		} else if Strings(field.Type.String()).HasPrefix("core.Foundry[") {
			if f, ok := reflectType.FieldByName("beamType"); ok {
				reflectType = f.Type
			}
		}
	case reflect.Slice:
		multi = true
		optional = true
		reflectType = field.Type.Elem()
	case reflect.Map:
		multi = true
		optional = true
		reflectType = field.Type.Elem()
		if reflectType.Kind() == reflect.Slice {
			many = true
			reflectType = reflectType.Elem()
		}
	default:
	}

	beams := this.FindBeamsByAttributes(reflectType, attributes)

	switch {
	case len(beams) == 0 && !optional:
		return beams, NewError("InjectionError", "Not enough candidates", "type", reflectType)
	case len(beams) > 1 && !multi:
		var primary Beam
		for _, beam := range beams {
			if this.IsPrimaryBeam(beam) {
				if primary != nil {
					return nil, NewError("InjectionError", "Only one beam of same type must be marked as 'primary'.", "type", reflectType)
				}
				primary = beam
			}
		}
		if primary != nil {
			beams = []Beam{primary}
		}
		if len(beams) > 1 {
			return nil, NewError("InjectionError", "More than one beam qualifies, you should mark one as primary.", "type", reflectType)
		}
	case len(beams) > 1 && multi && field.Type.Kind() == reflect.Map && !many:
		groupBy := QualifierAttribute
		if options["GroupBy"] != "" {
			groupBy = options["GroupBy"]
		}
		beamMap := map[string][]Beam{}

		for _, beam := range beams {
			attribute := beam.Attributes()[groupBy]
			if attribute == "" {
				def := options["Default"]
				if def == "" {
					continue
				}
				attribute = def
			}
			if _, ok := beamMap[attribute]; !ok {
				beamMap[attribute] = []Beam{beam}
				continue
			}
			return nil, NewError("InjectionError", "More thant one value for a map field. Make map element a slice or restrict on more attributes", "type", reflectType)
		}
	default:
	}

	return beams, nil
}

func (this *Registry) GetAllBeams() []Beam {
	this.lock.RLock()
	defer this.lock.RUnlock()
	var beams []Beam
	for beam := range this.beams {
		beams = append(beams, beam)
	}
	return beams
}

func (this *Registry) GetAllCreateableBeams() []Beam {
	var beams []Beam
	for _, beam := range this.GetAllBeams() {
		if this.isBeamCreatable(beam) {
			beams = append(beams, beam)
		}
	}
	return beams
}

func (this *Registry) GetAllInjectableBeams() []Beam {
	var beams []Beam
	for _, beam := range this.GetAllBeams() {
		if this.isBeamInjectable(beam) {
			beams = append(beams, beam)
		}
	}
	return beams
}

func (this *Registry) GetAllInitializableBeams() []Beam {
	var beams []Beam
	for _, beam := range this.GetAllBeams() {
		if this.isBeamInitializable(beam) {
			beams = append(beams, beam)
		}
	}
	return beams
}

func (this *Registry) GetBeamChildren(beam Beam) []Beam {
	beams := []Beam{}
	for child, parent := range this.parent {
		if parent == beam {
			beams = append(beams, child)
		}
	}
	return beams
}

func hasPostEventInFields(fields []reflect.StructField) bool {
	postevent := reflect.TypeFor[PostEventFilter]()
	for i := range fields {
		if fields[i].Type.Implements(postevent) {
			return true
		}
	}
	return false
}

func hasPostEventInGroups(groups []ParsedAnnotationGroup, seen map[reflect.Type]struct{}) bool {
	for i := range groups {
		groupType := groups[i].GroupType
		if _, checked := seen[groupType]; checked {
			continue
		}
		if hasPostEventInFields(groups[i].Fields) || hasPostEventInGroups(groups[i].Groups, seen) {
			return true
		}
		seen[groupType] = struct{}{}
	}
	return false
}

func validateGroupConditionTags(groups []ParsedAnnotationGroup, validated map[reflect.Type]struct{}) Error {
	for i := range groups {
		groupType := groups[i].GroupType
		if _, ok := validated[groupType]; ok {
			continue
		}
		for j := range groups[i].Fields {
			if _, err := DefaultTypeCache.ParseField(&groups[i].Fields[j]); err != nil {
				return err
			}
		}
		if err := validateGroupConditionTags(groups[i].Groups, validated); err != nil {
			return err
		}
		validated[groupType] = struct{}{}
	}
	return nil
}

func resolveFieldConditionEvaluator(field *reflect.StructField, groupType reflect.Type) (BeamConditionEvaluator, Error) {
	if eval, ok := DefaultTypeCache.InstantiateUniqueImplementer[BeamConditionEvaluator](field.Type); ok {
		return &fieldConditionEvaluator{
			field:       *field,
			groupType:   groupType,
			evaluator:   eval,
			isPostEvent: field.Type.Implements(reflect.TypeFor[PostEventFilter]()),
		}, nil
	}
	evaluators := DefaultTypeCache.FindTypesImplementing[BeamConditionEvaluator](field.Type)
	err := NewError("InvalidType", "Unable to find a Condition Evaluator", "evaluators", len(evaluators), "type", field.Type)
	err.LogError()
	return nil, err
}

type groupEvaluatorKey struct {
	groupType reflect.Type
	mode      AnnotationGroupMode
}

func buildGroupConditionEvaluator(group *ParsedAnnotationGroup, cache map[groupEvaluatorKey]BeamConditionEvaluator) (BeamConditionEvaluator, Error) {
	key := groupEvaluatorKey{groupType: group.GroupType, mode: group.Mode}
	if cached, ok := cache[key]; ok {
		return cached, nil
	}
	var conditions []BeamConditionEvaluator
	for i := range group.Fields {
		eval, err := resolveFieldConditionEvaluator(&group.Fields[i], group.GroupType)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, eval)
	}
	for i := range group.Groups {
		nestedEval, err := buildGroupConditionEvaluator(&group.Groups[i], cache)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, nestedEval)
	}
	var eval BeamConditionEvaluator
	if group.Mode == (AnnotationGroupMode{}.New().ANY) {
		eval = AnyConditions(conditions)
	} else {
		eval = AllConditions(conditions)
	}
	cache[key] = eval
	return eval, nil
}

//nolint:revive // ignore flag parameter
func (this *Registry) GetBeamCondition(beam Beam, includePost bool) (BeamConditionEvaluator, bool, Error) {
	reflectType := beam.AnnotatedType()

	groups, err := DefaultTypeCache.FindAnnotationGroups[BeamConditional](reflectType)
	if err != nil {
		return nil, false, err
	}
	directFields := DefaultTypeCache.FindFieldsForInterface[BeamConditional](reflectType)
	hasPost := hasPostEventInFields(directFields) || hasPostEventInGroups(groups, map[reflect.Type]struct{}{})

	if err := validateGroupConditionTags(groups, map[reflect.Type]struct{}{}); err != nil {
		return nil, false, err
	}
	for i := range directFields {
		if _, err := DefaultTypeCache.ParseField(&directFields[i]); err != nil {
			return nil, false, err
		}
	}

	var conditions []BeamConditionEvaluator
	groupCache := map[groupEvaluatorKey]BeamConditionEvaluator{}
	for i := range groups {
		groupEval, err := buildGroupConditionEvaluator(&groups[i], groupCache)
		if err != nil {
			return nil, false, err
		}
		conditions = append(conditions, groupEval)
	}
	for i := range directFields {
		if eval, resolveErr := resolveFieldConditionEvaluator(&directFields[i], nil); resolveErr == nil {
			conditions = append(conditions, eval)
		}
	}

	if len(conditions) == 0 {
		return nil, false, nil
	}

	root := &ConditionOnAllEvaluator{conditions: conditions}
	if !includePost && hasPost {
		return &passOneConditionEvaluator{root: root}, true, nil
	}
	return root, true, nil
}

func (this *Registry) GetBeamDefaultInstance(beam Beam) *Instance {
	this.lock.RLock()
	defer this.lock.RUnlock()
	return this.getBeamDefaultInstance(beam)
}

func (this *Registry) GetBeamParent(beam Beam) Beam {
	if parent, ok := this.parent[beam]; ok {
		return parent
	}
	return nil
}

func (this *Registry) GetBeamScopedInstance(ctx context.Context, beam Beam, parent *Instance) (*Instance, Error) {
	this.lock.RLock()
	defer this.lock.RUnlock()
	if beam.Scope() == (BeamScope{}.New().SINGLETON) {
		return this.getBeamDefaultInstance(beam), nil
	}
	if prevType := ctx.Value(PrototypeContextParentType); prevType != nil && ctx.Value(PrototypeContextProxyType) == nil {
		ctx = context.WithValue(ctx, PrototypeContextProxyType, prevType)
		ctx = context.WithValue(ctx, PrototypeContextProxyInstance, ctx.Value(PrototypeContextParentInstance))
	}
	ctx = context.WithValue(ctx, PrototypeContextParentType, parent.beam.Type())
	ctx = context.WithValue(ctx, PrototypeContextParentInstance, parent.instance)
	beamInstance := NewInstance(beam)
	err := Try(func() {
		RaiseErr(beamInstance.Create(ctx))
		RaiseErr(beamInstance.InjectWithContext(ctx))
		RaiseErr(beamInstance.InitializeWithContext(ctx))
	})
	if err != nil {
		return nil, err
	}
	return beamInstance, nil
}

func (this *Registry) GetInstance(beam Beam) any {
	return this.GetBeamDefaultInstance(beam).Get()
}

func (this *Registry) InitializeBeam(beam Beam) Error {
	this.lock.RLock()
	defer this.lock.RUnlock()
	if !this.isBeamInitializable(beam) {
		return NewError("InvalidBeamError", "Beam is not yet initializable")
	}
	instance := this.getBeamDefaultInstance(beam)
	return instance.Initialize()
}

func (this *Registry) InjectBeam(beam Beam) Error {
	this.lock.RLock()
	defer this.lock.RUnlock()
	if !this.isBeamInjectable(beam) {
		return NewError("InvalidBeamError", "Beam is not yet injectable")
	}
	if beam.Type().Kind() == reflect.Pointer && beam.Type().Elem().Kind() == reflect.Struct {
		for field := range beam.Type().Elem().Fields() {
			services.Get().Logger.Trace("Evaluating field to inject", "field.Name", field.Name, "beam", beam.Attributes()[QualifierAttribute])
			// TODO: Add parent type to call (instead of recurse)
			if !this.isFieldInjectable(&field, true) {
				services.Get().Logger.Trace("Beam not injectable", "field.Name", field.Name, "beam", beam.Attributes()[QualifierAttribute])
				return NewError("InvalidBeamError", "Beam not injectable", "field.Name", field.Name, "beam", beam.Attributes()[QualifierAttribute])
			}
		}
	}

	instance := this.getBeamDefaultInstance(beam)
	return instance.Inject()
}

func (this *Registry) IsChildBeam(beam Beam) bool {
	this.lock.RLock()
	defer this.lock.RUnlock()
	return this.isChildBeam(beam)
}

func (this *Registry) IsParentBeam(beam Beam) bool {
	this.lock.RLock()
	defer this.lock.RUnlock()
	return this.isParentBeam(beam)
}

func (this *Registry) IsPrimaryBeam(beam Beam) bool {
	_, primary := beam.Attributes()["Primary"]
	return primary
}

func (this *Registry) Register(beam Beam) Error {
	this.lock.Lock()
	defer this.lock.Unlock()
	return this.register(beam)
}

func (this *Registry) Reset() {
	this.lock.Lock()
	defer this.lock.Unlock()
	clear(this.beams)
	clear(this.parent)
	clear(this.providers)
}

func (this *Registry) UnregisterBeam(beam Beam) {
	this.lock.Lock()
	defer this.lock.Unlock()
	this.unregisterBeam(beam)
}

func (this *Registry) getBeamDefaultInstance(beam Beam) *Instance {
	if instance, ok := this.beams[beam]; ok {
		return instance
	}
	return nil
}

func (this *Registry) isBeamCreatable(beam Beam) bool {
	instance := this.getBeamDefaultInstance(beam)
	return instance.Status().Compare(InstanceStatus{}.New().CREATED) < 0
}

func (this *Registry) isBeamInjectable(beam Beam) bool {
	instance := this.getBeamDefaultInstance(beam)
	return instance.Status().Compare(InstanceStatus{}.New().CREATED) == 0
}

func (this *Registry) isBeamInitializable(beam Beam) bool {
	instance := this.getBeamDefaultInstance(beam)
	return instance.Status().Compare(InstanceStatus{}.New().INJECTED) == 0
}

func (this *Registry) isChildBeam(beam Beam) bool {
	_, ok := this.parent[beam]
	return ok
}

//nolint:revive // flag-parameter
func (this *Registry) isFieldInjectable(field *reflect.StructField, recurse bool) bool {
	if recurse && field.Anonymous && field.Type.Kind() == reflect.Struct /* && field.Tag == "" */ {
		for f := range field.Type.Fields() {
			if !this.isFieldInjectable(&f, false) {
				return false
			}
		}
		return true
	}
	if beams, err := this.FindBeamsForStructField(field); err != nil {
		if err.Name() == "InvalidParameter" {
			services.Get().Logger.Trace("Field is not meant to be injected")
			return true
		}
		err.LogError()
		return false
	} else {
		for _, beam := range beams {
			if this.GetBeamDefaultInstance(beam).Status().Compare(InstanceStatus{}.New().CREATED) < 0 {
				services.Get().Logger.Trace("Found beam but it is not created", "beam", beam.Attributes()[QualifierAttribute])
				return false
			}
		}
	}
	return true
}

func (this *Registry) isParentBeam(beam Beam) bool {
	for _, parent := range this.parent {
		if parent == beam {
			return true
		}
	}
	return false
}

func (this *Registry) register(beam Beam) Error {
	if err := validateBeam(beam, this.parent[beam]); err != nil {
		err.LogError()
		return err
	}
	if _, ok := this.beams[beam]; !ok {
		this.beams[beam] = NewInstance(beam)
	}

	return nil
}

func (this *Registry) registerProvider(reflectType reflect.Type, provider BeamProvider) (Beam, Error) {
	parent, beams, err := provider.ProvideBeam(reflectType, GetContainer())
	if err != nil {
		return nil, err
	}

	if parent == nil {
		return nil, NewError("InvalidType", "Bean must be a pointer to a struct")
	}

	if parent.Scope() != (BeamScope{}.New().SINGLETON) {
		return nil, NewError("InvalidScope", "Provider parent beam must be a Singleton", "type", parent.Type())
	}

	if err := validateBeam(parent, this.parent[parent]); err != nil {
		return nil, err
	}
	// Validate the whole provider before changing either registry map.
	for _, beam := range beams {
		if err := validateBeam(beam, parent); err != nil {
			return nil, err
		}
	}

	if _, ok := this.beams[parent]; !ok {
		this.beams[parent] = NewInstance(parent)
	}
	for _, beam := range beams {
		this.parent[beam] = parent
		if _, ok := this.beams[beam]; !ok {
			this.beams[beam] = NewInstance(beam)
		}
	}
	return parent, nil
}

func (this *Registry) unregisterBeam(beam Beam) {
	delete(this.beams, beam)
	delete(this.parent, beam)
}

func validateBeam(beam, parent Beam) Error {
	if beam.Type().Kind() == reflect.Interface && parent != nil {
		return nil
	}
	for field := range beam.Type().Elem().Fields() {
		af := ParseAnnotationFieldSyntax(&field)
		if af == nil {
			continue
		}
		if err := af.Err(); err != nil {
			return err
		}
		if !af.Inject() {
			continue
		}
		switch field.Type.Kind() {
		case reflect.Interface:
			continue
		case reflect.Pointer:
			if t := field.Type.Elem().Kind(); t == reflect.Struct {
				continue
			}
		case reflect.Slice:
			if t := field.Type.Elem().Kind(); t == reflect.Interface {
				continue
			} else if t == reflect.Pointer && field.Type.Elem().Elem().Kind() == reflect.Struct {
				continue
			}
		case reflect.Map:
			if field.Type.Key().Kind() == reflect.String {
				if field.Type.Elem().Kind() == reflect.Interface ||
					(field.Type.Elem().Kind() == reflect.Pointer &&
						field.Type.Elem().Elem().Kind() == reflect.Struct) ||
					(field.Type.Elem().Kind() == reflect.Slice &&
						(field.Type.Elem().Elem().Kind() == reflect.Interface ||
							(field.Type.Elem().Elem().Kind() == reflect.Pointer &&
								field.Type.Elem().Elem().Elem().Kind() == reflect.Struct))) {
					continue
				}
			}
		case reflect.Struct:
			if Strings(field.Type.String()).HasPrefix("lang.Optional[") {
				continue
			}
			if Strings(field.Type.String()).HasPrefix("core.Foundry[") {
				continue
			}
		default:
		}
		return NewError("InvalidFieldError", "Field type not valid", "qualifier", beam.Attributes()[QualifierAttribute], "field.Name", field.Name, "field.type", field.Type)
	}
	return nil
}

/*
func (this *Registry) IsBeamInitialized(beam *DefaultBeam) bool {
	instance := beam.Instance()
	return instance.Status() >= Initialized
}
*/

/*
func (this *Registry) SetBeamParent(beam, parent Beam) {
	this.parent[beam] = parent
}
*/
