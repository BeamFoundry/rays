# Changelog

## [0.6.0](https://github.com/BeamFoundry/rays/compare/v0.5.0...v0.6.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* **core,container,docs:** core.BeamRunner now embeds core.Application. Structs defining Run(*sync.WaitGroup) with other stereotypes (such as Component or Service) no longer implement BeamRunner and are not invoked by Container.Run(); embed Application (or a stereotype derived from it) instead.
* **core,container,utils:** ScheduledTask struct tags are now capitalized (Cron, FixedRate, FixedDelay, InitialDelay instead of cron, fixedRate, fixedDelay, initialDelay); InitializingContext adds TypeCache() *TypeCache; Singleton and Prototype now embed BeamScopeMarker instead of BeamScopeAnnotation.
* **i18n,boot:** LocaleMessageBundle.LoadLocalizedMessages, AddTranslation, AddCardinal, AddOrdinal, and AddRange now return an error.
* **core,scheduler,container:** `core.Scheduled` has been renamed to `core.ScheduledTask`.

### Features

* **boot,config,i18n,services,autoconfig:** add Rays-scoped localization and MessageSourceValidator for Config ([#48](https://github.com/BeamFoundry/rays/issues/48)) ([2d8ef79](https://github.com/BeamFoundry/rays/commit/2d8ef7976f75ddac059f5363eca7a9890fca1370))
* **config,boot,container:** support rays.profiles.active, negated ConditionalOnProfile, and YAML-only boot defaults ([#47](https://github.com/BeamFoundry/rays/issues/47)) ([4bf0843](https://github.com/BeamFoundry/rays/commit/4bf084362041ba4b833cacd03d6de1015c1dac6c))
* **config,core,util:** decompose Config and add JSON and Java .properties loaders ([#80](https://github.com/BeamFoundry/rays/issues/80)) ([862314f](https://github.com/BeamFoundry/rays/commit/862314f86381e999366782ed3c29634b18601220))
* **config,core:** support literal '[' and ']' characters in configuration path segments ([#88](https://github.com/BeamFoundry/rays/issues/88)) ([2607811](https://github.com/BeamFoundry/rays/commit/2607811ff42c2138a403e5cbc856fe19896abb0f))
* **core,container,docs:** add ConditionalOnAll and ConditionalOnAny condition grouping ([#52](https://github.com/BeamFoundry/rays/issues/52)) ([33d63ce](https://github.com/BeamFoundry/rays/commit/33d63ce20c8f90ef60d519e74f656b7719537ef1))
* **core,container,docs:** require Application stereotype on BeamRunner ([#59](https://github.com/BeamFoundry/rays/issues/59)) ([7b75d2c](https://github.com/BeamFoundry/rays/commit/7b75d2ce033cd42e19a93d9134a7caf4a4ef04c0))
* **core,container,utils:** centralize annotation tag parsing via TypeCache ([#51](https://github.com/BeamFoundry/rays/issues/51)) ([4990515](https://github.com/BeamFoundry/rays/commit/499051584c7ced471de1cb90a80f937df173ca6c))
* **core,docs:** support derived BeamAttributes via DerivedBeamAttributeEvaluator ([#57](https://github.com/BeamFoundry/rays/issues/57)) ([51d22d8](https://github.com/BeamFoundry/rays/commit/51d22d87ef93592117ebb8c00e0ac82c467dee80))
* **core,scheduler,container,autoconfig:** add LaunchTask boot phase … ([#39](https://github.com/BeamFoundry/rays/issues/39)) ([4c0ed26](https://github.com/BeamFoundry/rays/commit/4c0ed26d86b3ee786d62ab8fda83624ae6f2b6ea))
* **core,tx:** add BeforeCommit, AfterCommit, and AfterRollback hooks to TransactionManager ([#70](https://github.com/BeamFoundry/rays/issues/70)) ([b729824](https://github.com/BeamFoundry/rays/commit/b729824ee7700e7acb8a7b19f606502d905fe4d9))
* **logger,boot,core:** add live package-scoped loggers via LoggerForPackage ([#69](https://github.com/BeamFoundry/rays/issues/69)) ([d936559](https://github.com/BeamFoundry/rays/commit/d936559ec61e0ba6783bb169721cc5b04186b58d))
* **make,scripts,docs:** add dual-branch release preflight and hardening Makefile targets ([#66](https://github.com/BeamFoundry/rays/issues/66)) ([05f2b8e](https://github.com/BeamFoundry/rays/commit/05f2b8e0de33d9fc8b0b3891839090f0d22c9bcf))
* **messaging,container:** add implementation-agnostic messaging abstractions and declarative MessageListener support ([#72](https://github.com/BeamFoundry/rays/issues/72)) ([f9ba80d](https://github.com/BeamFoundry/rays/commit/f9ba80d7d761fde0eb85d6ddcf78e21366fc96e2))


### Bug Fixes

* **boot:** avoid blocking non-factory lookups on factory-deferred package entries ([d936559](https://github.com/BeamFoundry/rays/commit/d936559ec61e0ba6783bb169721cc5b04186b58d))
* **boot:** make package logger readiness panic-safe and guard re-entrant handler init ([d936559](https://github.com/BeamFoundry/rays/commit/d936559ec61e0ba6783bb169721cc5b04186b58d))
* **boot:** repair failed package loggers in place and isolate per-goroutine pending syncs ([d936559](https://github.com/BeamFoundry/rays/commit/d936559ec61e0ba6783bb169721cc5b04186b58d))
* **config,boot:** reject sequence-valued map subconfigs via GetMapSubConfig ([#49](https://github.com/BeamFoundry/rays/issues/49)) ([920bcd5](https://github.com/BeamFoundry/rays/commit/920bcd58300f46f19b047e35d95ce09c66b4110f))
* **config:** anchor YAML config filename regexp and allow digits and … ([#45](https://github.com/BeamFoundry/rays/issues/45)) ([1230d9f](https://github.com/BeamFoundry/rays/commit/1230d9f6c05b4fc3d41064889d169f3e89834c46))
* **config:** anchor YAML config filename regexp and allow digits and single-char names ([1230d9f](https://github.com/BeamFoundry/rays/commit/1230d9f6c05b4fc3d41064889d169f3e89834c46))
* **config:** report missing map segment in KeyNotFoundError key attribute ([6d66665](https://github.com/BeamFoundry/rays/commit/6d66665a87a0e401eed45dd11f8c6d4d4a284958))
* **container:** leave the registry unchanged when a provider fails validation ([#79](https://github.com/BeamFoundry/rays/issues/79)) ([5f9eda5](https://github.com/BeamFoundry/rays/commit/5f9eda5c4cf7e0788511ed556d557642cf60c2a0))
* **core,boot,container:** harden exported tag binding, validation keys, and @ injection parsing ([#74](https://github.com/BeamFoundry/rays/issues/74)) ([3e26a0b](https://github.com/BeamFoundry/rays/commit/3e26a0b2554c9c668f097373800ddcd5ed21a5ce))
* **logger:** guard dynamic writer comparability in wrapOutput and nil proxy in NewTrackedChild ([d936559](https://github.com/BeamFoundry/rays/commit/d936559ec61e0ba6783bb169721cc5b04186b58d))
* **makefile:** import Makefile corrections ([#68](https://github.com/BeamFoundry/rays/issues/68)) ([d2e1a84](https://github.com/BeamFoundry/rays/commit/d2e1a849e132b983b748d784a672eb5959ac5c02))


### Performance Improvements

* **util:** add zero-allocation fast paths to AntMatcher ([#60](https://github.com/BeamFoundry/rays/issues/60)) ([7bccc09](https://github.com/BeamFoundry/rays/commit/7bccc0958cf77bbab3821c6eac6cd12619ea8362))


### Code Refactoring

* **core,scheduler,container:** rename task annotations to ScheduledTask/InitializingTask and config to rays.scheduler.init ([e3b27b3](https://github.com/BeamFoundry/rays/commit/e3b27b3bd8515da8b76d9a63fafdce02f87e30d9))
* **i18n,boot:** return registration errors from LocaleMessageBundle methods ([#50](https://github.com/BeamFoundry/rays/issues/50)) ([c0878f1](https://github.com/BeamFoundry/rays/commit/c0878f1b6c9fdfa908804b7c6fa0dc926440f2b6))

## [0.5.0](https://github.com/BeamFoundry/rays/compare/v0.5.0-rc4...v0.5.0) (2026-12-03)


### Miscellaneous Chores

* **docs:** have hugo regenerate the documentation only on release tags ([#37](https://github.com/BeamFoundry/rays/issues/37)) ([366d70f](https://github.com/BeamFoundry/rays/commit/366d70f9e40fcc922634102180e522663c64f105))

## [0.5.0-rc4](https://github.com/BeamFoundry/rays/compare/v0.5.0-rc3...v0.5.0-rc4) (2026-11-29)


### Features

* **scheduler,container:** add fixed-pool task scheduler, Scheduled a… ([#34](https://github.com/BeamFoundry/rays/issues/34)) ([8af8845](https://github.com/BeamFoundry/rays/commit/8af8845dc2bb898ea37a283113f866e52acbdda7))

## [0.5.0-rc3](https://github.com/BeamFoundry/rays/compare/v0.5.0-rc2...v0.5.0-rc3) (2026-11-24)


### Features

* **core,logger:** add WrapLoggingHandler and BeamPreDestroy shutdown… ([#31](https://github.com/BeamFoundry/rays/issues/31)) ([cbca01b](https://github.com/BeamFoundry/rays/commit/cbca01bc69863617dfb77bb77a29f6ff981a6c94))


### Miscellaneous Chores

* **release:** Prepare version 0.5.0-rc3 ([2cfc3e4](https://github.com/BeamFoundry/rays/commit/2cfc3e4039a94e6f90d8751403f267f81a9596ca))

## [0.5.0-rc2](https://github.com/BeamFoundry/rays/compare/v0.5.0-rc1...v0.5.0-rc2) (2026-11-20)


### Bug Fixes

* **container:** restore non-blocking error handling for slice, map, a… ([#29](https://github.com/BeamFoundry/rays/issues/29)) ([291b929](https://github.com/BeamFoundry/rays/commit/291b929b17232a45bbd7893f4b1369250622ae50))
* **container:** restore non-blocking error handling for slice, map, and optional injections ([291b929](https://github.com/BeamFoundry/rays/commit/291b929b17232a45bbd7893f4b1369250622ae50))


### Miscellaneous Chores

* **release:** prepare version v0.5.0-rc2 ([dc42dd4](https://github.com/BeamFoundry/rays/commit/dc42dd4b9afa508ecfeee591f7964f8d246ec43e))

## [0.5.0-rc1](https://github.com/BeamFoundry/rays/compare/v0.4.2...v0.5.0-rc1) (2026-11-20)


### ⚠ BREAKING CHANGES

* **tx:** Transactional[T] now embeds TransactionProvider and only exposes Get() *T; transaction lifecycle and goroutine-local context.Context are managed via TransactionManager.

### Features

* **container:** rename BeamPostConstructWithContext to BeamPrototypeWithContext and enforce Prototype hook order ([8879414](https://github.com/BeamFoundry/rays/commit/887941437130f88fc8c6b0dd80e2e12364c6b95d))
* **tx:** add coordinated TransactionManager and propagate nested Pr… ([#27](https://github.com/BeamFoundry/rays/issues/27)) ([c441738](https://github.com/BeamFoundry/rays/commit/c4417385e3be504fffede0e6a1cd008c85e70ba5))


### Bug Fixes

* **container:** guard InnerBeamPostConstruct reflection against unexported embedded structs ([b624efe](https://github.com/BeamFoundry/rays/commit/b624efeecd84b533e768cfddbb251b115cbcd9e8))
* **container:** reject Prototype provider parents, run hooks on interface-backed prototypes, and harden doc examples ([fe14485](https://github.com/BeamFoundry/rays/commit/fe14485ca359026f3350d4d6f605b89a1e2fb893))
* **release:** Restore .release-please-manifest.json file ([6d56788](https://github.com/BeamFoundry/rays/commit/6d5678897c4f748c63705abcadf12c1a44067198))


### Miscellaneous Chores

* prepare v0.5.0-rc1 ([d0c5df9](https://github.com/BeamFoundry/rays/commit/d0c5df9c9b400ea0bf8768ec926d1c492352b44e))
