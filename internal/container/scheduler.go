package container

import (
	"fmt"
	"reflect"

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
			DefaultTypeCache.FindFieldForInterface[Stereotype](t) == nil {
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

			scheduledField := DefaultTypeCache.FindFieldWithAnnotation[ScheduledTask](aType)
			initField := DefaultTypeCache.FindFieldWithAnnotation[InitializingTask](aType)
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
				if _, err := DefaultTypeCache.ParseField(initField); err != nil {
					return NewError("InitializationError", "InitializingTask annotation does not support struct tags", "beam", beam.Type(), "method", mt.Name, "tag", string(initField.Tag), "cause", err.Error())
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

			spec, err := parseScheduledTag(DefaultTypeCache, scheduledField.Tag)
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

func parseScheduledTag(tc *TypeCache, tag reflect.StructTag) (scheduledSpec, Error) {
	field := reflect.StructField{
		Name:      "ScheduledTask",
		Type:      reflect.TypeFor[ScheduledTask](),
		Tag:       tag,
		Anonymous: true,
	}
	vals, err := tc.ParseField(&field)
	if err != nil {
		return scheduledSpec{}, NewError("InitializationError", err.Message(), "tag", string(tag))
	}

	var (
		spec    scheduledSpec
		matched int
	)

	if cronExpr, ok := vals.Get[string]("Cron"); ok {
		spec.scheduleType = boot.ScheduleTypes.CRON
		spec.param = cronExpr
		spec.scheduled = true
		matched++
	}
	if fixedRate, ok := vals.Get[string]("FixedRate"); ok {
		spec.scheduleType = boot.ScheduleTypes.FIXED_RATE
		spec.param = fixedRate
		spec.scheduled = true
		matched++
	}
	if fixedDelay, ok := vals.Get[string]("FixedDelay"); ok {
		spec.scheduleType = boot.ScheduleTypes.FIXED_DELAY
		spec.param = fixedDelay
		spec.scheduled = true
		matched++
	}
	if initialDelay, ok := vals.Get[string]("InitialDelay"); ok {
		spec.initialDelay = initialDelay
	}

	if matched > 1 {
		return scheduledSpec{}, NewError("InitializationError", "ScheduledTask annotation must specify at most one of Cron, FixedRate, or FixedDelay")
	}

	return spec, nil
}
