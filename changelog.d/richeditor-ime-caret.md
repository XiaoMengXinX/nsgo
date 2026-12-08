### Fixed

- Let input methods move a rich editor's caret: its hidden input holds the paragraph with the caret and follows the input's selection, so iOS's space bar trackpad and Android keyboards' cursor swipes move it, and iOS reports a Backspace at the start of a non-empty field. The headless `nsgotest` field types and deletes at its selection (#3487 by @XiaoMengXinX).
