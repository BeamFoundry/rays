package container

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/BeamFoundry/rays/internal/boot"
	"github.com/BeamFoundry/rays/internal/services"
	"github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/core"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type (
	ScheduleType        = boot.ScheduleType
	SchedulerProperties = boot.SchedulerProperties
	TaskScheduler       = boot.TaskScheduler
)

type scheduledSpec struct {
	param        string
	initialDelay string
	scheduleType boot.ScheduleType
	scheduled    bool
}

type pendingScheduledTask struct {
	beamType   reflect.Type
	task       func()
	methodName string
	spec       scheduledSpec
}

type pendingInitializingTask struct {
	beamType   reflect.Type
	task       func() Error
	methodName string
}

func (this *Container) registerSchedulerTasks() Error {
	singleton := BeamScope{}.New().SINGLETON
	errType := reflect.TypeFor[error]()
	var initTasks []pendingInitializingTask
	var scheduledTasks []pendingScheduledTask

	for _, beam := range this.GetAllBeams() {
		t := beam.Type()
		if this.IsChildBeam(beam) || beam.Scope() != singleton ||
			(t.Kind() != reflect.Struct && (t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct)) ||
			FindFieldForInterface[Stereotype](t) == nil {
			continue
		}

		for mt := range t.Methods() {
			if mt.Type.NumIn() != 2 {
				continue
			}
			aType, aValue := this.GetMethodAnnotedType(&mt)
			if !aValue.IsValid() {
				continue
			}

			scheduledField := FindFieldWithAnnotation[ScheduledTask](aType)
			initField := FindFieldWithAnnotation[InitializingTask](aType)
			if scheduledField == nil && initField == nil {
				continue
			}
			if scheduledField != nil && initField != nil {
				return NewError("InitializationError", "Method cannot declare both ScheduledTask and InitializingTask annotations", "beam", beam.Type(), "method", mt.Name)
			}

			if initField != nil {
				if mt.Type.NumOut() > 1 || (mt.Type.NumOut() == 1 && !mt.Type.Out(0).Implements(errType)) {
					return NewError("InitializationError", "InitializingTask method must return nothing, error, or Error", "beam", beam.Type(), "method", mt.Name)
				}
				if initField.Tag != "" {
					return NewError("InitializationError", "InitializingTask annotation does not support struct tags", "beam", beam.Type(), "method", mt.Name, "tag", string(initField.Tag))
				}
				if !this.launchTasksEnabled() {
					continue
				}

				instance := this.GetBeamDefaultInstance(beam).Get()
				if err := this.InjectMethodAnnotedValue(aValue, instance); err != nil {
					return err
				}

				methodVal := reflect.ValueOf(instance).Method(mt.Index)
				args := []reflect.Value{aValue}
				beamType := beam.Type()
				methodName := mt.Name
				initTasks = append(initTasks, pendingInitializingTask{
					beamType:   beamType,
					methodName: methodName,
					task: func() Error {
						err := extractInitializingTaskError(methodVal.Call(args))
						if err != nil {
							err.LogError("beam", beamType, "method", methodName)
						}
						return err
					},
				})
				continue
			}

			if mt.Type.NumOut() != 0 {
				continue
			}

			spec, err := parseScheduledTag(scheduledField.Tag)
			if err != nil {
				return err
			}
			if !this.schedulerEnabled() {
				continue
			}

			instance := this.GetBeamDefaultInstance(beam).Get()
			if err := this.InjectMethodAnnotedValue(aValue, instance); err != nil {
				return err
			}

			methodVal := reflect.ValueOf(instance).Method(mt.Index)
			args := []reflect.Value{aValue}
			scheduledTasks = append(scheduledTasks, pendingScheduledTask{
				beamType:   beam.Type(),
				methodName: mt.Name,
				spec:       spec,
				task: func() {
					methodVal.Call(args)
				},
			})
		}
	}

	sched := this.Scheduler()
	for _, entry := range initTasks {
		services.Get().Logger.Debug("Registering InitializingTask", "beam", entry.beamType, "method", entry.methodName)
		if err := sched.ScheduleBootTask(entry.task); err != nil {
			sched.Stop()
			return err
		}
	}

	for _, entry := range scheduledTasks {
		var err Error
		if entry.spec.scheduled {
			services.Get().Logger.Debug("Registering scheduled task", "beam", entry.beamType, "method", entry.methodName, "type", entry.spec.scheduleType.String(), "param", entry.spec.param, "initialDelay", entry.spec.initialDelay)
			if entry.spec.initialDelay != "" {
				err = sched.ScheduleTaskWithInitialDelay(entry.task, entry.spec.scheduleType, entry.spec.param, entry.spec.initialDelay)
			} else {
				err = sched.ScheduleTask(entry.task, entry.spec.scheduleType, entry.spec.param)
			}
		} else {
			services.Get().Logger.Debug("Registering one-shot background task", "beam", entry.beamType, "method", entry.methodName, "initialDelay", entry.spec.initialDelay)
			if entry.spec.initialDelay != "" {
				err = sched.LaunchTaskWithInitialDelay(entry.task, entry.spec.initialDelay)
			} else {
				err = sched.LaunchTask(entry.task)
			}
		}
		if err != nil {
			sched.Stop()
			return err
		}
	}

	return nil
}

func extractInitializingTaskError(ret []reflect.Value) Error {
	if len(ret) == 0 {
		return nil
	}
	val := ret[0]
	if val.Kind() == reflect.Interface {
		if val.IsNil() {
			return nil
		}
		raw := val.Interface()
		if utils.IsNil(raw) {
			return NewError("InitializingTaskError", fmt.Sprintf("InitializingTask returned non-nil %s with nil value (%T)", val.Type(), raw))
		}
	} else if utils.IsNil(val.Interface()) {
		return nil
	}
	raw := val.Interface()
	if err, ok := raw.(Error); ok {
		return err
	}
	return NewErrorFrom(raw.(error))
}

func parseScheduledTag(tag reflect.StructTag) (scheduledSpec, Error) {
	var (
		spec    scheduledSpec
		matched int
	)

	remaining := strings.TrimSpace(string(tag))
	for remaining != "" {
		colonIdx := strings.IndexByte(remaining, ':')
		if colonIdx <= 0 || colonIdx+1 >= len(remaining) || remaining[colonIdx+1] != '"' {
			return scheduledSpec{}, NewError("InitializationError", "Invalid ScheduledTask struct tag syntax", "tag", string(tag))
		}
		key := remaining[:colonIdx]
		rest := remaining[colonIdx+2:]
		before, after, ok := strings.Cut(rest, "\"")
		if !ok {
			return scheduledSpec{}, NewError("InitializationError", "Invalid ScheduledTask struct tag syntax", "tag", string(tag))
		}
		val := before
		remaining = strings.TrimSpace(after)

		switch key {
		case "cron":
			spec.scheduleType = boot.ScheduleTypes.CRON
			spec.param = val
			spec.scheduled = true
			matched++
		case "fixedRate":
			spec.scheduleType = boot.ScheduleTypes.FIXED_RATE
			spec.param = val
			spec.scheduled = true
			matched++
		case "fixedDelay":
			spec.scheduleType = boot.ScheduleTypes.FIXED_DELAY
			spec.param = val
			spec.scheduled = true
			matched++
		case "initialDelay":
			spec.initialDelay = val
		default:
			return scheduledSpec{}, NewError("InitializationError", "Unsupported struct tag on ScheduledTask annotation", "key", key)
		}
	}

	if matched > 1 {
		return scheduledSpec{}, NewError("InitializationError", "ScheduledTask annotation must specify at most one of cron, fixedRate, or fixedDelay")
	}

	return spec, nil
}
