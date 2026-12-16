### Fixed

- Keep Android backdrop filters blurring what lies behind them after a view in their container is restyled, scrolled or moved, which left a frosted bar showing only its tint (#4802 by @XiaoMengXinX).
- Keep Android frosted bars inside a container blurring its content once children it had left out off screen come back, as when a pushed page slides into view (#4802 by @XiaoMengXinX).
