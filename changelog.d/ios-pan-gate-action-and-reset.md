### Fixed

- Deliver iOS pan gesture phases from UIKit's target-action and cancel active pans on recognizer reset so competing scroll views or system gestures cannot leave `PanValues` stranded (#3334 by @XiaoMengXinX).
