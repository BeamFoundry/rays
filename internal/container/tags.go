package container

import (
	"reflect"
	"strings"

	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type AnnotationField struct {
	field      *reflect.StructField
	attributes map[string]string
	options    map[string]string
	err        Error
	inject     bool
}

// ParseAnnotationFieldSyntax parses a member field's `@` tag syntax and identifies
// Inject/Autowired annotations without resolving `${...}` configuration placeholders
// (safe to call before BootLoader initializes configuration).
func ParseAnnotationFieldSyntax(field *reflect.StructField) *AnnotationField {
	return parseAnnotationField(field, nil)
}

// NewAnnotationField parses a member field's `@` tag and resolves `${...}` configuration
// placeholders on Inject/Autowired options and attribute payloads.
func NewAnnotationField(field *reflect.StructField) *AnnotationField {
	return parseAnnotationField(field, DefaultTypeCache.ResolveTagValue)
}

func parseAnnotationField(field *reflect.StructField, resolve func(string) (string, Error)) *AnnotationField {
	if field == nil {
		return nil
	}
	annotation, ok := field.Tag.Lookup("@")
	if !ok {
		return nil
	}
	isAnonInterface := field.Anonymous && field.Type != nil && field.Type.Kind() == reflect.Interface
	annotated := &AnnotationField{
		field:      field,
		attributes: map[string]string{},
		options:    map[string]string{},
	}
	parsed, err := ParseAtTagRaw(annotation)
	if err != nil {
		if isAnonInterface && isStructMarkerAtTag(annotation) {
			return nil
		}
		annotated.err = err
		return annotated
	}

	hasInject := false
	for _, component := range parsed {
		if strings.EqualFold(component.Name, "Autowired") || strings.EqualFold(component.Name, "Inject") {
			hasInject = true
			break
		}
	}
	if !hasInject {
		return annotated
	}

	annotated.inject = true
	for _, component := range parsed {
		switch {
		case strings.EqualFold(component.Name, "Autowired"),
			strings.EqualFold(component.Name, "Inject"):
			if !component.HasBraces {
				continue
			}
			entries, entryErr := ParseAtEntries(component.RawBody)
			if entryErr != nil {
				annotated.err = entryErr
				return annotated
			}
			for _, entry := range entries {
				if !entry.HasValue {
					continue
				}
				val := entry.Value
				if resolve != nil {
					resolved, resolveErr := resolve(val)
					if resolveErr != nil {
						annotated.err = resolveErr
						return annotated
					}
					val = resolved
				}
				annotated.options[entry.Key] = val
			}
		default:
			if !component.HasBraces || component.RawBody == "" {
				annotated.attributes[component.Name] = ""
				continue
			}
			val := component.RawBody
			if resolve != nil {
				resolved, resolveErr := resolve(val)
				if resolveErr != nil {
					annotated.err = resolveErr
					return annotated
				}
				val = resolved
			}
			annotated.attributes[component.Name] = val
		}
	}
	return annotated
}

func isStructMarkerAtTag(annotation string) bool {
	_, entries, err := ParseStructAtTag(annotation)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.HasValue {
			if strings.ContainsAny(entry.Key, "{}") {
				return false
			}
		} else if strings.EqualFold(entry.Value, "Inject") || strings.EqualFold(entry.Value, "Autowired") || strings.ContainsAny(entry.Value, "{}") {
			return false
		}
	}
	return true
}

func (this *AnnotationField) Attributes() map[string]string {
	return this.attributes
}

func (this *AnnotationField) Options() map[string]string {
	return this.options
}

func (this *AnnotationField) Inject() bool {
	return this.inject
}

func (this *AnnotationField) Err() Error {
	return this.err
}
