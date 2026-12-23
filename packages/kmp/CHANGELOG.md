# Changelog

Changes to the Kotlin Multiplatform artifacts, `org.meshtastic:protobufs` and
`org.meshtastic:protobufs-serialization`. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions follow the protobufs release tags; releases before
the first section below are described only in their GitHub Releases.

## [Unreleased]

## [2.8.4] - 2026-12-21

### Added

- Add radar view fields to DisplayConfig (#935)

### Changed

- Deprecate the Range Test module config, admin type and portnum (#1057)
- Deprecate three Serial_Mode values firmware never implemented (#1186)
- Update dependency com.squareup.wire:wire-runtime to v7.2.2 (#1187)
- Update dependency com.squareup.wire:wire-schema to v7.2.2 (#1188)
- Update plugin com.squareup.wire to v7.2.2 (#1190)
- Update Gradle to v9.9.2 (#1191)
- Add Meshnology W15 hardware model (#1192)
- Update plugin com.android.kotlin.multiplatform.library to v9.5.2 (#1193)
- Add MAX31865 telemetry sensor type (#1194)
- Add M5Stack SolarNode definition in mesh.proto (#1195)
- Add keyboard_backlight mode (#1199)
- Add a TAKDetection annotation to TAKPacketV2 (#1201)
- Update plugin com.android.kotlin.multiplatform.library to v9.5.3 (#1202)
- Update Gradle to v9.9.3 (#1207)
- Build with the Kotlin Toolchain (#1208)
- Update plugin org.jetbrains.kotlin.multiplatform to v2.5.0 (#1211)
- Local-only waypoints and position privacy zones (#1214)
- Add SGP40 telemetry sensor type (#1215)
- Add RAK11722 node definition to mesh.proto (#1225)
- Add FactoryProfile for flasher-written factory defaults (#1234)
- Add web_allowed_origin (#1237)
- Battery display and calibration proto (#850)
- Fixing the confusing field description of the RangeTestConfig (#906)
