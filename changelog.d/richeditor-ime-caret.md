### Added

- `Input.OnCaretDrag` takes a keyboard's caret control, iOS's space bar trackpad, rather than letting the field move its own selection, so an editor that draws its own text moves its caret through its own lines; the headless `nsgotest` drives it with `DragCaret` (#3487 by @XiaoMengXinX).

### Fixed

- Let input methods move a rich editor's caret: its hidden input holds the document's textblocks, a line each, and follows the input's selection, so Android keyboards' cursor swipes move it from one paragraph to the next, iOS's space bar trackpad moves it up and down through the editor's lines, and iOS reports a Backspace at the start of a non-empty field. The headless `nsgotest` field types and deletes at its selection (#3487 by @XiaoMengXinX).
