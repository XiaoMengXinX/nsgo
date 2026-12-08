### Added

- `Input.OnCaretDrag` takes a keyboard's caret control, iOS's space bar trackpad, rather than letting the field move its own selection, so an editor that draws its own text moves its caret through its own lines; the headless `nsgotest` drives it with `DragCaret` (#3487 by @XiaoMengXinX).

### Fixed

- Let input methods move a rich editor's caret: its hidden input holds the document's textblocks, a line each, and follows the input's selection, so Android keyboards' cursor swipes move it from one paragraph to the next, iOS's space bar trackpad moves it up and down through the editor's lines, and iOS reports a Backspace at the start of a non-empty field. The headless `nsgotest` field types and deletes at its selection (#3487 by @XiaoMengXinX).
- macOS reports an input's selection after the edit that moves it, and no longer reports the caret where setting the input's text leaves it, so a selection the app sets with the text holds (#3487 by @XiaoMengXinX).
- Preserve later paragraphs, multi-line code blocks and inline formatting when typing in a rich editor on Windows and iOS (#3487 by @XiaoMengXinX).

### Changed

- A rich editor's hidden input holds the document's text while it has the focus, so tests that find the editor's text with `text:` scope it to `id:rich-editor-content` (#3487 by @XiaoMengXinX).
