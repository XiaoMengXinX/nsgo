### Fixed

- Keep Android backdrop filters from redrawing, on every frame, what a view with an opaque background hides, such as the pages under a pushed page, and what lies off screen, such as a pager's other pages; wide blurs work on a downsampled backdrop (#4764 by @XiaoMengXinX).
