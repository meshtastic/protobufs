# Changelog fragments

A pull request whose change a Kotlin consumer would notice may add a file here, and never edits `CHANGELOG.md`.
The KMP release folds the fragments into `CHANGELOG.md` and deletes them. Every merged pull request that changed a
`.proto` or `packages/kmp` and has no fragment gets one entry from its title, so a fragment is only needed to say more
than the title does.

One file per change, named `<name>.<section>.md`. `<name>` is the pull request number, so the fragment replaces that
pull request's title entry. `<section>` is one of `breaking`, `added`, `changed`, `deprecated`,
`removed`, `fixed` or `security`, which map to the `### Breaking`, `### Added` and so on headings of `CHANGELOG.md`.

The file holds one or more `- ` bullets written exactly as they will appear in `CHANGELOG.md`, with continuation lines
indented two spaces and no blank lines between them:

```markdown
- `Config.DisplayConfig` gains `compass_orientation_offset`.
```

`scripts/changelog.sh check` validates the files and `scripts/changelog.sh preview` prints `[Unreleased]` as the
release will fold it. Run both from `packages/kmp`.
