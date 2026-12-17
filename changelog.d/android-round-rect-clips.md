### Changed

- Clip and draw Android views with circular or elliptical rounded corners as round rects, which the GPU renderer clips and fills analytically instead of rendering a coverage mask in every frame, as rounded avatars and buttons in scrolling lists did (#4837 by @XiaoMengXinX).
