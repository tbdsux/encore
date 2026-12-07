# Android apps (`apps/android`)

Native Kotlin + Jetpack Compose clients for Android phones and tablets (Phase 3) and Android TV, Google TV and Fire TV (Phase 4), sharing one Kotlin core (plan §8.1, §11.1). They talk to the Go core only through the `packages/protocol` contracts.

Nothing builds here yet: this README is the plan. The Gradle project arrives with Phase 3, together with the Android SDK in CI, so no unbuildable skeleton sits in the repository meanwhile.

## Stack

| Concern  | Choice                                                                                                   |
| :------- | :------------------------------------------------------------------------------------------------------- |
| Language | Kotlin, Jetpack Compose (phones/tablets) and Compose for TV (`androidx.tv`)                              |
| Build    | Gradle wrapper with Kotlin DSL and a version catalog (`gradle/libs.versions.toml`)                       |
| Audio    | `Oboe` and C++ DSP (Signalsmith Stretch) through JNI/NDK: low-latency playback, pitch/tempo, mic capture |
| Network  | REST `/api/v1` + WebSocket `/ws/room/:roomId`, `kotlinx.serialization` models                            |
| Casting  | Google Cast sender                                                                                       |

## Planned modules

| Module          | Kind            | Phase | Responsibility                                                                                           |
| :-------------- | :-------------- | :---- | :------------------------------------------------------------------------------------------------------- |
| `:core-karaoke` | Android library | 3     | API/WebSocket client, `.ksong` store, Oboe/NDK DSP, Google Cast, design tokens: the ~80% both apps share |
| `:app-mobile`   | Application     | 3     | Phone/tablet app: offline `.ksong` player, Phone-as-a-Mic, guest remote                                  |
| `:app-tv`       | Application     | 4     | Android TV / Google TV / Fire TV app: 10-foot Stage and party host, leanback launcher entry              |

Both apps depend only on `:core-karaoke`; it never depends on them. Releases are tagged `android/vX.Y.Z`.

## Shared sources, single copies

- **Design tokens.** `packages/tokens` generates `packages/tokens/src/EncoreTokens.gen.kt` (Compose constants in package `encore.tokens`). `:core-karaoke` adds that one file to its `main` Kotlin source set straight from `packages/tokens/src`: Gradle, unlike SwiftPM, compiles sources outside the module directory, so there is no copy and no symlink. The apps bundle the Figtree and Bricolage Grotesque fonts (OFL) under `res/font`.
- **Protocol.** Kotlin models are generated at build time into `build/generated` from `packages/protocol/schemas/*.schema.json`, `openapi.yaml` (REST) and `asyncapi.yaml` (room events), never committed by hand. Tests decode `packages/protocol/fixtures/*.json` in place, as the TypeScript tests do, so a contract change breaks this client too. (Swift decodes only `manifest.json` so far, and no Go test reads the fixtures yet.)

## Commands (once the Gradle project exists)

```bash
./gradlew check
./gradlew :app-mobile:assembleDebug
./gradlew :app-tv:assembleDebug
```

These are not part of `bun run check` or Turborepo, so contributors without Android Studio can still run the root checks. CI runs them in a path-filtered Android workflow (`apps/android/**`, `packages/protocol/**`, `packages/tokens/**`, plan §11.3).
