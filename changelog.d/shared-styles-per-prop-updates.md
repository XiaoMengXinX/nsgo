### Added

- Add `core.SharedStyle` (`ShareStyle`, `Style.Share`) and NSH-aligned incremental `core.Element` operations (`NewElementOf`, `ElementKind`, `StyleState`, `ElementProp` constructors, `SetStyle`, `SetSharedStyle`, `SetStateStyle`, `SetSharedStateStyle`, `SetClass`, `SetClassList`, `SetText`, `SetSpans`, `SetProp`, `SetProps`, `Kind`, `Ref`) so external renderers such as `nsgo-tsx` can share styles across elements and update individual props without retaining full element/style copies (#4685, #4796 by @oneo-me).

### Changed

- Share resolved Tailwind `nodeClasses` across nodes with identical classes in the same environment and track `core.Element` ownership with a node flag instead of allocating `nodeExtra`, cutting classed-view and element per-node memory (#4685, #4796 by @oneo-me).
