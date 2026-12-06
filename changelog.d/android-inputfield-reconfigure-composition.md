### Fixed

- Keep Android IME composition active across single-line `InputField` reconfigures, avoiding repeated `setSingleLine(true)` calls after clearing filters that triggered `setText(getText())` on Android 17 (#3303 by @XiaoMengXinX).
