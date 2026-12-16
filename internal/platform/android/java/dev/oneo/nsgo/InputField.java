package dev.oneo.nsgo;

import android.content.ClipboardManager;
import android.content.Context;
import android.graphics.Rect;
import android.graphics.drawable.ColorDrawable;
import android.os.Build;
import android.text.Editable;
import android.text.InputFilter;
import android.text.InputType;
import android.text.SpannableString;
import android.text.Spanned;
import android.text.TextWatcher;
import android.view.ActionMode;
import android.view.KeyEvent;
import android.view.Menu;
import android.view.MenuItem;
import android.view.View;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputConnectionWrapper;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.ScrollView;
import java.io.DataInputStream;
import java.io.IOException;
import java.util.ArrayList;

/**
 * An input's EditText, as NSH's InputBox: it counts the user's edits,
 * answers maxLength (an InputFilter) and Return (SubmitBehavior) natively,
 * reports selections, keys and compositions, and holds a value the app
 * sets during a composition until it ends, since setting the text restarts
 * the input method, which commits the pre-edit text.
 */
final class InputField extends EditText {
    /** What the field tells the engine. */
    interface Listener {
        boolean has(int kind);

        void send(int kind, long count, int index, String text, boolean finished);

        void blur();

        /** Offers an IME's Return to the keymap; null is a software action or committed newline. */
        boolean keyBinding(KeyEvent event);

        /** The caret is at (x, y), w by h, in points in the field's parent. */
        void caret(float x, float y, float w, float h);

        /** The user pasted text and data (as Go's readPaste reads it). */
        void paste(String text, String data);

        /** The multiline field's scroll offset and vertical scroll range, in points. */
        void scroll(float x, float y, float maxY);

        /** The user chose Cut, Copy or Select all from the touch edit menu. */
        void editAction(int action);
    }

    /** core.SubmitBehavior's codes, as InputConfig.Submit resolves them. */
    static final int SUBMIT = 1, BLUR_AND_SUBMIT = 2, NEWLINE = 3;

    private final Listener listener;
    /** Edits reported to the engine. */
    long count;
    /** The text as last reported or set. */
    private String known = "";
    private boolean multiline;
    private boolean readonly, disabled;
    private int maxLength;
    private InputFilter.LengthFilter lengthFilter;
    private int submit = BLUR_AND_SUBMIT;
    private boolean applying, configured;
    private boolean inComposition;
    private String composed = "";
    private String pendingText;
    private long pendingCount;
    /** Inside the text watcher, where replacing the text would corrupt the IME's edit. */
    private boolean watching;
    private int selStart = -1, selEnd = -1;
    /** core.PasteReport: a paste is only reported. */
    private boolean pasteReport;
    /** The floating edit menu ItemEditMenu opened on this input, while open. */
    private ActionMode editMenu;
    private float menuX, menuY, menuWidth, menuHeight, menuDensity;
    private int menuActions;
    private boolean caretPosted;
    /** A multiline field's lines' height, the glyphs centered in each as in a Text; null for the font's own. */
    private Text.LineHeight lineHeight;
    /** Padding in points, carried on the field while a multiline ScrollHost fills the padding box. */
    private float padTop, padRight, padBottom, padLeft;
    /** The ScrollView hosting a multiline field inside its padding box, or null when single-line. */
    private ScrollView host;
    private boolean hideIndicator;
    private float lastScrollX, lastScrollY, lastScrollMax;
    private boolean scrollReported;

    /**
     * A multiline field's scroll view, filling the input's padding box so its
     * vertical scroll bar runs along the edges while the field inside carries
     * the padding and scrolls under it.
     */
    static final class ScrollHost extends ScrollView {
        private final InputField field;

        ScrollHost(Context context, InputField field) {
            super(context);
            this.field = field;
            setFillViewport(true);
            setClipToPadding(false);
            setVerticalScrollBarEnabled(!field.hideIndicator);
            setHorizontalScrollBarEnabled(false);
            setScrollBarStyle(View.SCROLLBARS_OUTSIDE_OVERLAY);
            setNestedScrollingEnabled(true);
            setFocusable(false);
            setFocusableInTouchMode(false);
            setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        }

        @Override
        protected void onScrollChanged(int x, int y, int oldX, int oldY) {
            super.onScrollChanged(x, y, oldX, oldY);
            field.caretMoved();
            field.reportScroll(false);
        }
    }

    InputField(Context context, Listener listener) {
        super(context);
        this.listener = listener;
        setBackground(null);
        setPadding(0, 0, 0, 0);
        // The line's height from its own font, as Text's StaticLayout has it:
        // fallback fonts' taller metrics (HyperOS's sans-serif has them) would
        // put the centered text above the middle of the field.
        if (android.os.Build.VERSION.SDK_INT >= 28) setFallbackLineSpacing(false);
        setSingleLine(true);
        setInputType(InputType.TYPE_CLASS_TEXT);
        setImeOptions(EditorInfo.IME_ACTION_DONE);
        addTextChangedListener(new TextWatcher() {
            @Override public void beforeTextChanged(CharSequence s, int a, int b, int c) {}
            @Override public void onTextChanged(CharSequence s, int a, int b, int c) {}
            @Override public void afterTextChanged(Editable s) {
                spanLines(s);
                if (applying) return;
                // Reconfiguring sets the same text again: only real edits count.
                String text = s.toString();
                // A composition that starts or changes is reported before the
                // text holding it, one that ends after the text it committed.
                boolean composingNow = BaseInputConnection.getComposingSpanStart(s) >= 0;
                watching = true;
                try {
                    if (composingNow) syncComposition();
                    if (!text.equals(known)) {
                        known = text;
                        count++;
                        listener.send(Protocol.EVENT_CHANGE_TEXT, count, 0, text, false);
                    }
                    if (!composingNow) syncComposition();
                } finally {
                    watching = false;
                }
            }
        });
        setOnEditorActionListener((v, action, event) -> {
            if (listener.keyBinding(event)) return true;
            // A hardware Enter breaks the line where Return does, and with
            // Shift or Alt in any multiline input.
            if (multiline && event != null
                    && (submit == NEWLINE || event.isShiftPressed() || event.isAltPressed())) return false;
            if (event == null) key("Enter");
            // A hardware Enter reports its down and its up: act once.
            if (event != null && event.getAction() != KeyEvent.ACTION_DOWN) return true;
            submitted();
            return true;
        });
    }

    @Override
    public boolean onKeyDown(int code, KeyEvent event) {
        if (code == KeyEvent.KEYCODE_ENTER && listener.keyBinding(event)) return true;
        // Hardware keys, and keys the keyboard sends as key events.
        if (code == KeyEvent.KEYCODE_DEL) key("Backspace");
        else if (code == KeyEvent.KEYCODE_ENTER) key("Enter");
        else if (event.getUnicodeChar() != 0) key(String.valueOf((char) event.getUnicodeChar()));
        return super.onKeyDown(code, event);
    }

    @Override
    public boolean onKeyUp(int code, KeyEvent event) {
        if (code == KeyEvent.KEYCODE_ENTER && listener.keyBinding(event)) return true;
        // The up of an Enter whose down submitted must not move the focus.
        if (code == KeyEvent.KEYCODE_ENTER && submit != NEWLINE) return true;
        return super.onKeyUp(code, event);
    }

    @Override
    public InputConnection onCreateInputConnection(EditorInfo info) {
        InputConnection connection = super.onCreateInputConnection(info);
        // TextView hides the action key of multiline inputs; one that submits
        // shows it, as React Native does.
        if (multiline && submit != NEWLINE) info.imeOptions &= ~EditorInfo.IME_FLAG_NO_ENTER_ACTION;
        return connection == null ? null : new KeyConnection(connection);
    }

    @Override
    protected void onSelectionChanged(int start, int end) {
        super.onSelectionChanged(start, end);
        // After the layout takes the text the selection moved with.
        if (!caretPosted) {
            caretPosted = true;
            post(() -> {
                caretPosted = false;
                caretMoved();
            });
        }
        if (listener == null || applying || !listener.has(Protocol.EVENT_SELECTION_CHANGE)) return;
        if (start == selStart && end == selEnd) return;
        selStart = start;
        selEnd = end;
        listener.send(Protocol.EVENT_SELECTION_CHANGE, Math.max(start, end), Math.min(start, end), "", false);
    }

    /** Reports where the caret is, while the field has the focus, from its Layout. */
    void caretMoved() {
        if (listener == null || !hasFocus() || !listener.has(Protocol.EVENT_CARET_MOVE)) return;
        android.text.Layout l = getLayout();
        float density = getResources().getDisplayMetrics().density;
        if (l == null) {
            listener.caret(0, 0, 0, 0);
            return;
        }
        int at = Math.max(getSelectionEnd(), 0), line = l.getLineForOffset(at);
        float x = l.getPrimaryHorizontal(at) + getTotalPaddingLeft() - getScrollX() + getLeft();
        float top = l.getLineTop(line) + getTotalPaddingTop() - getScrollY() + getTop();
        float bottom = l.getLineBottom(line) + getTotalPaddingTop() - getScrollY() + getTop();
        if (host != null) {
            x += host.getLeft() - host.getScrollX();
            top += host.getTop() - host.getScrollY();
            bottom += host.getTop() - host.getScrollY();
        }
        listener.caret(x / density, top / density, 2, (bottom - top) / density);
    }

    @Override
    protected void onScrollChanged(int x, int y, int oldX, int oldY) {
        super.onScrollChanged(x, y, oldX, oldY);
        caretMoved();
        if (multiline) reportScroll(false);
    }

    /** The multiline field's vertical scroll range in points. */
    float maxScrollYPoints() {
        if (!multiline || length() == 0) return 0;
        float density = getResources().getDisplayMetrics().density;
        if (host != null && host.getHeight() > 0) {
            return Math.max(getHeight() - host.getHeight(), 0) / density;
        }
        android.text.Layout l = getLayout();
        if (l == null) return 0;
        int visible = getHeight() - getTotalPaddingTop() - getTotalPaddingBottom();
        return Math.max(l.getHeight() - visible, 0) / density;
    }

    /** Reports the multiline field's scroll offset and vertical scroll range to the engine. */
    void reportScroll(boolean force) {
        if (listener == null || !multiline) return;
        float density = getResources().getDisplayMetrics().density;
        float x = Math.max(host != null ? host.getScrollX() : getScrollX(), 0) / density;
        float y = Math.max(host != null ? host.getScrollY() : getScrollY(), 0) / density;
        float maxY = maxScrollYPoints();
        if (!force && scrollReported && x == lastScrollX && y == lastScrollY && maxY == lastScrollMax) return;
        scrollReported = true;
        lastScrollX = x;
        lastScrollY = y;
        lastScrollMax = maxY;
        listener.scroll(x, y, maxY);
    }

    /** ItemScrollTo: moves a multiline field's scroll offset to (x, y) in points. */
    void scrollToPoints(float x, float y) {
        if (!multiline) return;
        float density = getResources().getDisplayMetrics().density;
        int maxPx = Math.round(maxScrollYPoints() * density);
        int targetY = Math.min(Math.max(Math.round(y * density), 0), maxPx);
        int prevY = host != null ? host.getScrollY() : getScrollY();
        if (targetY != prevY) {
            scrollReported = false;
            if (host != null) host.scrollTo(0, targetY); else scrollTo(0, targetY);
        } else {
            reportScroll(true);
        }
    }

    @Override
    public boolean onTextContextMenuItem(int id) {
        if ((id == android.R.id.paste || id == android.R.id.pasteAsPlainText) && listener != null
                && listener.has(Protocol.EVENT_PASTE)) {
            boolean insert = reportPaste();
            if (!insert) return true;
        }
        return super.onTextContextMenuItem(id);
    }

    /**
     * Reports the clipboard as a paste: its text, its HTML, the local
     * files it names and the bytes of the images it holds. Returns
     * whether its text goes in.
     */
    private boolean reportPaste() {
        android.content.ClipboardManager cm =
                (android.content.ClipboardManager) getContext().getSystemService(Context.CLIPBOARD_SERVICE);
        android.content.ClipData clip = cm == null ? null : cm.getPrimaryClip();
        StringBuilder text = new StringBuilder(), html = new StringBuilder(), data = new StringBuilder();
        for (int i = 0; clip != null && i < clip.getItemCount(); i++) {
            android.content.ClipData.Item item = clip.getItemAt(i);
            android.net.Uri uri = item.getUri();
            if (uri != null && "file".equals(uri.getScheme())) {
                Protocol.appendPasteURI(data, uri.toString());
            } else if (uri != null) {
                String mime = getContext().getContentResolver().getType(uri);
                if (mime != null && mime.startsWith("image/")) {
                    try (java.io.InputStream s = getContext().getContentResolver().openInputStream(uri)) {
                        java.io.ByteArrayOutputStream b = new java.io.ByteArrayOutputStream();
                        byte[] buf = new byte[16384];
                        for (int n; s != null && (n = s.read(buf)) > 0; ) b.write(buf, 0, n);
                        Protocol.appendPasteFile(data, mime, b.toByteArray());
                    } catch (IOException | SecurityException e) {
                        // An image the app may not read is left out.
                    }
                    continue;
                }
            }
            CharSequence t = item.getText();
            if (t != null) text.append(t);
            String h = item.getHtmlText();
            if (h != null) html.append(h);
        }
        Protocol.appendPasteHTML(data, html.toString());
        listener.paste(text.toString(), data.toString());
        return text.length() > 0 && !pasteReport;
    }

    @Override
    protected void onFocusChanged(boolean focused, int direction, android.graphics.Rect previous) {
        if (!focused) {
            closeEditMenu();
            // A composition does not outlive the focus; end it before View's
            // focus listener reports the blur.
            endComposition();
        }
        super.onFocusChanged(focused, direction, previous);
        if (focused) {
            post(this::caretMoved);
        }
    }

    @Override
    protected void onDetachedFromWindow() {
        closeEditMenu();
        super.onDetachedFromWindow();
    }

    /**
     * Ends an active IME composition, keeping its text and reporting any
     * unreported text change before the composition's end.
     */
    private void endComposition() {
        clearComposingText();
        Editable text = getText();
        if (text != null) {
            String current = text.toString();
            if (!current.equals(known)) {
                known = current;
                count++;
                listener.send(Protocol.EVENT_CHANGE_TEXT, count, 0, current, false);
            }
        }
        syncComposition();
    }

    /**
     * Reads what ItemInput appends after the fields NsgoView reads, and
     * applies it with the keyboard type, mask and editability.
     */
    void configure(DataInputStream in, int keyboard, boolean masked, boolean readonly, boolean disabled,
            float density) throws IOException {
        boolean multiline = Protocol.flag(in.readUnsignedByte(), 0);
        int maxLength = in.readInt();
        int submit = in.readUnsignedByte();
        int returnKey = in.readUnsignedByte();
        int capitalize = in.readUnsignedByte();
        int flags = in.readUnsignedByte();
        boolean noAutoCorrect = Protocol.flag(flags, 0), hideCaret = Protocol.flag(flags, 1);
        boolean hideIndicator = Protocol.flag(flags, 2);
        String autofill = Protocol.readString(in);
        int placeholderColor = in.readInt(), selectionColor = in.readInt();
        pasteReport = in.readUnsignedByte() == 1;
        padTop = in.readFloat();
        padRight = in.readFloat();
        padBottom = in.readFloat();
        padLeft = in.readFloat();

        boolean restart = configured && multiline && this.submit != submit;
        boolean lineModeChanged = this.multiline != multiline;
        if (lineModeChanged) {
            scrollReported = false;
            lastScrollX = 0;
            lastScrollY = 0;
            lastScrollMax = 0;
        }
        this.multiline = multiline;
        this.submit = submit;
        this.hideIndicator = hideIndicator;
        if (host != null) {
            host.setVerticalScrollBarEnabled(!hideIndicator);
        }
        setVerticalScrollBarEnabled(multiline && host == null && !hideIndicator);
        setHorizontalScrollBarEnabled(false);
        int type = NsgoView.inputType(keyboard, masked && !multiline);
        if ((type & InputType.TYPE_MASK_CLASS) == InputType.TYPE_CLASS_TEXT) {
            // core.AutoCapitalize: sentences, none, words, characters.
            switch (capitalize) {
                case 0: type |= InputType.TYPE_TEXT_FLAG_CAP_SENTENCES; break;
                case 2: type |= InputType.TYPE_TEXT_FLAG_CAP_WORDS; break;
                case 3: type |= InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS; break;
                default: break;
            }
            type |= noAutoCorrect ? InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS : InputType.TYPE_TEXT_FLAG_AUTO_CORRECT;
            if (multiline) type |= InputType.TYPE_TEXT_FLAG_MULTI_LINE;
        }
        if ((readonly || disabled) && inComposition) {
            endComposition();
        }
        boolean typeChanged = getInputType() != type;
        if (lineModeChanged || typeChanged) {
            int selection = getSelectionEnd();
            // Before the input type: setSingleLine replaces a password's
            // transformation, and repeating it while single-line on API 37
            // can re-add TextView's LengthFilter via setText and end IME composition.
            applying = true;
            if (lineModeChanged) {
                setSingleLine(!multiline);
                if (multiline) {
                    setMaxLines(Integer.MAX_VALUE);
                    setVerticalScrollBarEnabled(false);
                }
            }
            // Setting the input type restarts the keyboard, so only on change.
            if (typeChanged) setInputType(type);
            if (selection >= 0 && selection <= length()) setSelection(selection);
            applying = false;
        }
        int ime;
        switch (returnKey) {
            case 1: ime = EditorInfo.IME_ACTION_DONE; break;
            case 2: ime = EditorInfo.IME_ACTION_GO; break;
            case 3: ime = EditorInfo.IME_ACTION_NEXT; break;
            case 4: ime = EditorInfo.IME_ACTION_SEARCH; break;
            case 5: ime = EditorInfo.IME_ACTION_SEND; break;
            default: ime = multiline && submit == NEWLINE ? EditorInfo.IME_ACTION_NONE : EditorInfo.IME_ACTION_DONE;
        }
        if (getImeOptions() != ime) setImeOptions(ime);
        applyMaxLength(maxLength, lineModeChanged);
        this.readonly = readonly;
        this.disabled = disabled;
        // Without a key listener the field takes no input but still selects.
        if (readonly) setKeyListener(null);
        setEnabled(!disabled);
        if (placeholderColor != 0) setHintTextColor(Text.argb(placeholderColor));
        setCursorVisible(!hideCaret);
        if (selectionColor != 0) {
            int c = Text.argb(selectionColor);
            if (Build.VERSION.SDK_INT >= 29) {
                setTextCursorDrawable(new ColorDrawable(c) {
                    @Override
                    public int getIntrinsicWidth() {
                        return Math.round(2 * density);
                    }
                });
            }
            setHighlightColor((c & 0x00ffffff) | 0x4d000000);
        }
        if (Build.VERSION.SDK_INT >= 26) {
            if (autofill == null || autofill.equals("-")) {
                setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_AUTO);
            } else if (autofill.isEmpty()) {
                setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
            } else {
                setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_YES);
                setAutofillHints(autofill);
            }
        }
        configured = true;
        // The keyboard reads the action key when the input connects.
        if (restart && hasFocus()) {
            InputMethodManager imm = (InputMethodManager) getContext().getSystemService(Context.INPUT_METHOD_SERVICE);
            if (imm != null) imm.restartInput(this);
        }
    }

    /**
     * Updates the app-configured LengthFilter while preserving any filters
     * TextView itself installs (such as its single-line LengthFilter on API 37).
     */
    private void applyMaxLength(int maxLength, boolean lineModeChanged) {
        int want = Math.max(0, maxLength);
        if (want == this.maxLength && (!lineModeChanged || lengthFilter == null)) {
            return;
        }
        InputFilter[] existing = getFilters();
        ArrayList<InputFilter> next = new ArrayList<>((existing != null ? existing.length : 0) + 1);
        if (existing != null) {
            for (InputFilter f : existing) {
                if (f != null && f != lengthFilter) next.add(f);
            }
        }
        InputFilter.LengthFilter replacement = want > 0 ? new InputFilter.LengthFilter(want) : null;
        if (replacement != null) next.add(replacement);
        lengthFilter = replacement;
        this.maxLength = want;
        setFilters(next.toArray(new InputFilter[0]));
    }

    boolean multiline() {
        return multiline;
    }

    float padTop() { return padTop; }
    float padRight() { return padRight; }
    float padBottom() { return padBottom; }
    float padLeft() { return padLeft; }

    void setHost(ScrollView host) {
        this.host = host;
        if (host != null) {
            host.setVerticalScrollBarEnabled(!hideIndicator);
        }
    }

    private void submitted() {
        listener.send(Protocol.EVENT_SUBMIT_EDITING, count, 0, getText().toString(), false);
        if (submit == BLUR_AND_SUBMIT) listener.blur();
    }

    private void key(String key) {
        if (listener.has(Protocol.EVENT_KEY_PRESS)) listener.send(Protocol.EVENT_KEY_PRESS, 0, 0, key, false);
    }

    /**
     * Reports a change of the composition and applies the value the app set
     * during it once it ends. Read from the composing span after every edit:
     * keyboards start, change and end compositions in many ways.
     */
    private void syncComposition() {
        Editable text = getText();
        int start = text == null ? -1 : BaseInputConnection.getComposingSpanStart(text);
        int end = text == null ? -1 : BaseInputConnection.getComposingSpanEnd(text);
        boolean now = start >= 0 && end >= 0 && start != end;
        String composedNow = now ? text.subSequence(Math.min(start, end), Math.max(start, end)).toString() : "";
        if (now == inComposition && composedNow.equals(composed)) return;
        inComposition = now;
        composed = composedNow;
        if (listener.has(Protocol.EVENT_COMPOSITION_CHANGE)) {
            listener.send(Protocol.EVENT_COMPOSITION_CHANGE, 0, 0, composedNow, !now);
        }
        if (!now && pendingText != null) {
            // Not from inside the text watcher: the edit that ended the
            // composition is still in progress there.
            if (watching) post(this::applyPending);
            else applyPending();
        }
    }

    private void applyPending() {
        if (inComposition || pendingText == null) return;
        String text = pendingText;
        pendingText = null;
        setValue(text, pendingCount);
    }

    /** ItemInputValue: the app's text unless the user typed since it saw count. */
    void setValue(String text, long count) {
        if (inComposition) {
            pendingText = text;
            pendingCount = count;
            return;
        }
        pendingText = null;
        if (count < this.count) return;
        this.count = count;
        if (text.contentEquals(getText())) return;
        int selection = getSelectionEnd();
        boolean atEnd = selection >= length();
        applying = true;
        beginBatchEdit();
        try {
            if (hasFocus()) {
                // TextView.setText invalidates the IME's input, interrupting
                // held backspace when a rich editor updates its input sink.
                Editable editable = getText();
                InputFilter[] filters = editable.getFilters();
                // Apply the field's filters as setText does, without the
                // editable's key listener and undo filter for user edits.
                editable.setFilters(getFilters());
                try {
                    editable.replace(0, editable.length(), text);
                } finally {
                    editable.setFilters(filters);
                }
            } else {
                setText(text);
            }
            known = getText().toString();
            setSelection(atEnd ? length() : Math.min(Math.max(selection, 0), length()));
        } finally {
            endBatchEdit();
            applying = false;
        }
    }

    /**
     * Gives the lines, and the hint's, the height px, 0 for the font's own,
     * centering the glyphs in each as Text lays out a text's lines.
     */
    void setLineHeights(int px, String hint) {
        if (px != (lineHeight == null ? 0 : lineHeight.height)) {
            Editable text = getText();
            if (lineHeight != null) text.removeSpan(lineHeight);
            lineHeight = px > 0 ? new Text.LineHeight(px) : null;
            spanLines(text);
        }
        if (lineHeight == null || hint.isEmpty()) {
            setHint(hint);
            return;
        }
        SpannableString spanned = new SpannableString(hint);
        spanned.setSpan(new Text.LineHeight(px), 0, hint.length(), Spanned.SPAN_INCLUSIVE_INCLUSIVE);
        setHint(spanned);
    }

    /** Keeps the line height over the whole text, which a new text or an edit at its ends leaves without it. */
    private void spanLines(Editable text) {
        if (lineHeight != null && (text.getSpanStart(lineHeight) != 0 || text.getSpanEnd(lineHeight) != text.length())) {
            text.setSpan(lineHeight, 0, text.length(), Spanned.SPAN_INCLUSIVE_INCLUSIVE);
        }
    }

    /** ItemSelection: selects start to end, clamped to the text. */
    void select(int start, int end) {
        int length = length();
        int s = Math.min(Math.max(start, 0), length);
        applying = true;
        setSelection(s, Math.min(Math.max(s, end), length));
        applying = false;
        selStart = getSelectionStart();
        selEnd = getSelectionEnd();
    }

    /**
     * ItemInsertText: replaces the current selection (or inserts at a collapsed
     * caret) with plain text in one native {@link Editable#replace} edit obeying
     * single-line, maxLength, readonly and disabled rules without re-triggering
     * paste or key-press events, keeping the editable's undo filter active.
     */
    void insertText(String text) {
        if (readonly || disabled || !isEnabled()) return;
        if (inComposition) {
            endComposition();
        }
        Editable editable = getText();
        if (editable == null) return;
        String current = editable.toString();
        int curLen = current.length();
        int rawA = getSelectionStart();
        int rawB = getSelectionEnd();
        if (rawA < 0 || rawB < 0) {
            rawA = selStart >= 0 ? selStart : curLen;
            rawB = selEnd >= 0 ? selEnd : rawA;
        }
        int rawStart = Math.min(Math.max(Math.min(rawA, rawB), 0), curLen);
        int rawEnd = Math.min(Math.max(Math.max(rawA, rawB), rawStart), curLen);
        int start = alignUTF16(current, rawStart);
        int end = alignUTF16(current, rawEnd);
        if (end < start) end = start;

        int replaced = end - start;
        String insert = text == null ? "" : text;
        String kept;
        if (insert.isEmpty()) {
            if (replaced == 0) return;
            kept = "";
        } else {
            String normalized = multiline ? insert : singleLine(insert);
            if (maxLength > 0) {
                int room = maxLength - (curLen - replaced);
                if (room <= 0) return;
                kept = clipUTF16(normalized, room);
                if (kept.isEmpty()) return;
            } else {
                kept = normalized;
            }
        }

        int prevSelStart = selStart, prevSelEnd = selEnd;
        applying = true;
        beginBatchEdit();
        try {
            editable.replace(start, end, kept);
            int caret = Math.min(start + kept.length(), editable.length());
            setSelection(caret, caret);
        } finally {
            endBatchEdit();
            applying = false;
        }
        String after = editable.toString();
        boolean changed = !after.equals(known);
        if (changed) {
            known = after;
            count++;
            listener.send(Protocol.EVENT_CHANGE_TEXT, count, 0, after, false);
        }
        int newStart = getSelectionStart(), newEnd = getSelectionEnd();
        if (newStart != prevSelStart || newEnd != prevSelEnd) {
            selStart = newStart;
            selEnd = newEnd;
            if (listener.has(Protocol.EVENT_SELECTION_CHANGE)) {
                listener.send(Protocol.EVENT_SELECTION_CHANGE, Math.max(newStart, newEnd), Math.min(newStart, newEnd), "", false);
            }
        }
        if ((changed || newStart != prevSelStart || newEnd != prevSelEnd) && !caretPosted) {
            caretPosted = true;
            post(() -> {
                caretPosted = false;
                caretMoved();
            });
        }
    }

    /** Aligns a UTF-16 offset to a Unicode scalar boundary, matching driver.UTF16Offset. */
    private static int alignUTF16(String s, int units) {
        if (units <= 0) return 0;
        if (units >= s.length()) return s.length();
        if (Character.isHighSurrogate(s.charAt(units - 1)) && Character.isLowSurrogate(s.charAt(units))) {
            return units + 1;
        }
        return units;
    }

    /** Cuts s to at most maxUnits UTF-16 code units without splitting a surrogate pair. */
    private static String clipUTF16(String s, int maxUnits) {
        if (maxUnits <= 0) return "";
        if (s.length() <= maxUnits) return s;
        int cut = maxUnits;
        if (cut > 0 && Character.isHighSurrogate(s.charAt(cut - 1)) && Character.isLowSurrogate(s.charAt(cut))) {
            cut--;
        }
        return s.substring(0, cut);
    }

    /** Replaces line breaks with single spaces, matching driver.SingleLine. */
    private static String singleLine(String s) {
        StringBuilder out = null;
        int n = s.length();
        for (int i = 0; i < n; i++) {
            char c = s.charAt(i);
            if (c != '\n' && c != '\r') {
                if (out != null) out.append(c);
                continue;
            }
            if (out == null) {
                out = new StringBuilder(n);
                out.append(s, 0, i);
            }
            if (c == '\r' && i + 1 < n && s.charAt(i + 1) == '\n') i++;
            out.append(' ');
        }
        return out == null ? s : out.toString();
    }

    /**
     * ItemEditMenu: opens the system's floating text toolbar clear of
     * {@code (x, y, width, height)} in surface points on {@code host}, offering
     * {@code actions} (Protocol.EDIT_*). Cut, Copy and Select all report
     * EVENT_EDIT_ACTION; Paste runs the field's own paste.
     */
    void openEditMenu(View host, float x, float y, float width, float height, int actions, float d) {
        menuX = x;
        menuY = y;
        menuWidth = width;
        menuHeight = height;
        menuActions = actions;
        menuDensity = d;
        if (editMenu != null) {
            editMenu.invalidate();
            editMenu.invalidateContentRect();
            return;
        }
        // Start from the surface (or modal's root): a floating toolbar anchors to the view that started it, and an editor's hidden sink is a 1x1 sliver at the caret.
        View origin = getRootView() == host.getRootView() ? host : getRootView();
        editMenu = origin.startActionMode(new ActionMode.Callback2() {
            @Override
            public boolean onCreateActionMode(ActionMode mode, Menu menu) {
                menu.add(Menu.NONE, android.R.id.cut, 0, android.R.string.cut);
                menu.add(Menu.NONE, android.R.id.copy, 1, android.R.string.copy);
                menu.add(Menu.NONE, android.R.id.paste, 2, android.R.string.paste);
                menu.add(Menu.NONE, android.R.id.selectAll, 3, android.R.string.selectAll);
                return true;
            }

            @Override
            public boolean onPrepareActionMode(ActionMode mode, Menu menu) {
                ClipboardManager cm = (ClipboardManager) getContext().getSystemService(Context.CLIPBOARD_SERVICE);
                boolean pastes = cm != null && cm.hasPrimaryClip();
                MenuItem cut = menu.findItem(android.R.id.cut);
                MenuItem copy = menu.findItem(android.R.id.copy);
                MenuItem paste = menu.findItem(android.R.id.paste);
                MenuItem selectAll = menu.findItem(android.R.id.selectAll);
                if (cut != null) cut.setVisible((menuActions & Protocol.EDIT_CUT) != 0);
                if (copy != null) copy.setVisible((menuActions & Protocol.EDIT_COPY) != 0);
                if (paste != null) paste.setVisible((menuActions & Protocol.EDIT_PASTE) != 0 && pastes);
                if (selectAll != null) selectAll.setVisible((menuActions & Protocol.EDIT_SELECT_ALL) != 0);
                return true;
            }

            @Override
            public boolean onActionItemClicked(ActionMode mode, MenuItem item) {
                int itemId = item.getItemId();
                if (itemId == android.R.id.cut) {
                    if (listener != null) listener.editAction(Protocol.EDIT_CUT);
                } else if (itemId == android.R.id.copy) {
                    if (listener != null) listener.editAction(Protocol.EDIT_COPY);
                } else if (itemId == android.R.id.selectAll) {
                    if (listener != null) listener.editAction(Protocol.EDIT_SELECT_ALL);
                } else if (itemId == android.R.id.paste) {
                    onTextContextMenuItem(android.R.id.paste);
                } else {
                    return false;
                }
                mode.finish();
                return true;
            }

            @Override
            public void onDestroyActionMode(ActionMode mode) {
                if (editMenu == mode) editMenu = null;
            }

            @Override
            public void onGetContentRect(ActionMode mode, View v, Rect out) {
                View root = v.getRootView() == host.getRootView() ? host : v.getRootView();
                int[] rootAt = new int[2], at = new int[2];
                root.getLocationOnScreen(rootAt);
                v.getLocationOnScreen(at);
                int left = Math.round(menuX * menuDensity) + rootAt[0] - at[0];
                int top = Math.round(menuY * menuDensity) + rootAt[1] - at[1];
                out.set(left, top, left + Math.round(menuWidth * menuDensity), top + Math.round(menuHeight * menuDensity));
            }
        }, ActionMode.TYPE_FLOATING);
    }

    /** Closes any edit menu {@link #openEditMenu} opened. */
    void closeEditMenu() {
        ActionMode m = editMenu;
        editMenu = null;
        if (m != null) m.finish();
    }

    /** Reports the keys of soft keyboards, which edit through the input connection. */
    private final class KeyConnection extends InputConnectionWrapper {
        private CharSequence composing;

        KeyConnection(InputConnection target) {
            super(target, true);
        }

        @Override
        public boolean setComposingText(CharSequence text, int position) {
            int before = composing == null ? 0 : composing.length();
            if (text.length() > before) key(text.subSequence(text.length() - 1, text.length()).toString());
            else if (text.length() < before) key("Backspace");
            composing = text;
            boolean done = super.setComposingText(text, position);
            syncComposition();
            return done;
        }

        @Override
        public boolean setComposingRegion(int start, int end) {
            boolean done = super.setComposingRegion(start, end);
            syncComposition();
            return done;
        }

        @Override
        public boolean finishComposingText() {
            composing = null;
            boolean done = super.finishComposingText();
            syncComposition();
            return done;
        }

        @Override
        public boolean commitText(CharSequence text, int position) {
            if (text.toString().equals("\n") && listener.keyBinding(null)) return true;
            String added = text.toString();
            if (composing != null && added.startsWith(composing.toString())) added = added.substring(composing.length());
            composing = null;
            if (added.equals("\n")) key("Enter");
            else if (!added.isEmpty()) key(added);
            // Keyboards that type Return as a line break: an input that
            // submits takes none.
            if (multiline && submit != NEWLINE && text.toString().equals("\n")) {
                submitted();
                return true;
            }
            boolean done = super.commitText(text, position);
            syncComposition();
            return done;
        }

        @Override
        public boolean deleteSurroundingText(int before, int after) {
            if (before > 0 || after > 0) key("Backspace");
            boolean done = super.deleteSurroundingText(before, after);
            syncComposition();
            return done;
        }

        @Override
        public boolean endBatchEdit() {
            boolean more = super.endBatchEdit();
            syncComposition();
            return more;
        }

        @Override
        public void closeConnection() {
            super.closeConnection();
            syncComposition();
        }
    }
}
