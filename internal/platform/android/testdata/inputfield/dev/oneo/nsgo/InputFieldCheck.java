package dev.oneo.nsgo;

import android.content.Context;
import android.text.InputFilter;
import android.view.KeyEvent;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * Exercises InputField's real Java implementation on the host JVM to verify
 * that ending a composition on blur, disable or read-only reports
 * EVENT_COMPOSITION_CHANGE(finished=true) before View's focus listener reports
 * EVENT_BLUR, keeps composed text, and applies or drops held values cleanly.
 */
public final class InputFieldCheck {
    private static final class Fixture {
        final List<String> events = new ArrayList<>();
        final InputField field;
        final InputConnection ic;

        Fixture(boolean notifyWatcherOnClear) {
            field = new InputField(new Context(), new InputField.Listener() {
                @Override public boolean has(int kind) {
                    return kind == Protocol.EVENT_COMPOSITION_CHANGE
                            || kind == Protocol.EVENT_CHANGE_TEXT
                            || kind == Protocol.EVENT_FOCUS
                            || kind == Protocol.EVENT_BLUR;
                }

                @Override public void send(int kind, long count, int index, String text, boolean finished) {
                    if (kind == Protocol.EVENT_CHANGE_TEXT) {
                        events.add("change:" + text);
                    } else if (kind == Protocol.EVENT_COMPOSITION_CHANGE) {
                        events.add(finished ? "comp:end" : "comp:" + text);
                    }
                }

                @Override public void blur() {
                    field.clearFocus();
                }

                @Override public boolean keyBinding(KeyEvent event) { return false; }
                @Override public void caret(float x, float y, float w, float h) {}
                @Override public void paste(String text, String data) {}
                @Override public void scroll(float x, float y, float maxY) {}
                @Override public void editAction(int action) {}
            });
            field.notifyWatcherOnClearComposing = notifyWatcherOnClear;
            field.setOnFocusChangeListener((v, focused) -> events.add(focused ? "focus" : "blur"));
            field.requestFocus();
            ic = field.onCreateInputConnection(new EditorInfo());
        }

        void configure(boolean readonly, boolean disabled) throws IOException {
            configure(false, 0, readonly, disabled);
        }

        void configure(boolean multiline, int maxLength, boolean readonly, boolean disabled) throws IOException {
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            DataOutputStream out = new DataOutputStream(buf);
            out.writeByte(multiline ? 1 : 0);
            out.writeInt(maxLength);
            out.writeByte(InputField.BLUR_AND_SUBMIT);
            out.writeByte(0); // returnKey
            out.writeByte(0); // capitalize
            out.writeByte(0); // flags
            out.writeInt(0);  // autofill length
            out.writeInt(0);  // placeholderColor
            out.writeInt(0);  // selectionColor
            out.writeByte(0); // pasteReport
            out.writeFloat(0);
            out.writeFloat(0);
            out.writeFloat(0);
            out.writeFloat(0);
            field.configure(new DataInputStream(new ByteArrayInputStream(buf.toByteArray())),
                    0, false, readonly, disabled, 1f);
        }
    }

    private static void expect(String name, List<String> got, String... want) {
        List<String> expected = Arrays.asList(want);
        if (!got.equals(expected)) {
            throw new AssertionError(name + ": events = " + got + ", want " + expected);
        }
    }

    private static void expectText(String name, InputField field, String want) {
        String got = field.getText().toString();
        if (!got.equals(want)) {
            throw new AssertionError(name + ": text = \"" + got + "\", want \"" + want + "\"");
        }
    }

    public static void main(String[] args) throws Exception {
        // 1. Blur while composing ends composition before View's focus listener reports blur,
        // both when clearComposingText does not notify TextWatchers and when it does.
        for (boolean notify : new boolean[] {false, true}) {
            Fixture f = new Fixture(notify);
            f.ic.setComposingText("ni", 1);
            f.field.clearFocus();
            f.field.flushPosted();
            expect("blur-notify=" + notify, f.events, "focus", "comp:ni", "change:ni", "comp:end", "blur");
            expectText("blur-notify=" + notify, f.field, "ni");
        }

        // 2. Unreported text edit present at blur reports change before composition end and blur.
        {
            Fixture f = new Fixture(false);
            f.ic.setComposingText("ni", 1);
            f.field.getText().replace(0, 2, "ni!");
            f.field.clearFocus();
            f.field.flushPosted();
            expect("unsynced-blur", f.events, "focus", "comp:ni", "change:ni", "change:ni!", "comp:end", "blur");
            expectText("unsynced-blur", f.field, "ni!");
        }

        // 3. Stale setValue held during composition is dropped on blur; fresh setValue is applied.
        {
            Fixture f = new Fixture(false);
            f.ic.setComposingText("ni", 1);
            f.field.setValue("stale", 0);
            f.field.clearFocus();
            f.field.flushPosted();
            expect("held-stale", f.events, "focus", "comp:ni", "change:ni", "comp:end", "blur");
            expectText("held-stale", f.field, "ni");
        }
        {
            Fixture f = new Fixture(true);
            f.ic.setComposingText("ni", 1);
            f.field.setValue("fresh", f.field.count);
            f.field.clearFocus();
            f.field.flushPosted();
            expect("held-fresh", f.events, "focus", "comp:ni", "change:ni", "comp:end", "blur");
            expectText("held-fresh", f.field, "fresh");
        }

        // 4. Blur without an active composition only reports blur.
        {
            Fixture f = new Fixture(false);
            f.field.clearFocus();
            expect("no-comp-blur", f.events, "focus", "blur");
        }

        // 5. Turning disabled while composing ends composition before blur with no duplicate end.
        {
            Fixture f = new Fixture(false);
            f.ic.setComposingText("ni", 1);
            f.configure(false, true);
            f.field.flushPosted();
            expect("disable-while-composing", f.events, "focus", "comp:ni", "change:ni", "comp:end", "blur");
            expectText("disable-while-composing", f.field, "ni");
        }

        // 6. Turning read-only while composing ends composition without blurring, and later blur emits only blur.
        {
            Fixture f = new Fixture(false);
            f.ic.setComposingText("ni", 1);
            f.configure(true, false);
            f.field.flushPosted();
            expect("readonly-while-composing", f.events, "focus", "comp:ni", "change:ni", "comp:end");
            f.field.clearFocus();
            expect("readonly-then-blur", f.events, "focus", "comp:ni", "change:ni", "comp:end", "blur");
            expectText("readonly-then-blur", f.field, "ni");
        }

        // 7. Reconfiguring a single-line input during composition (e.g. width change when a clear button
        // appears) must not repeat setSingleLine, drop the system LengthFilter, or clear the composing span.
        {
            Fixture f = new Fixture(false);
            f.configure(false, 0, false, false);
            int singleBefore = f.field.singleLineCalls;
            int filtersBefore = f.field.setFiltersCalls;
            int selBefore = f.field.setSelectionCalls;
            f.ic.setComposingText("n", 1);
            // Layout relayout re-runs configure with unchanged single-line / maxLength settings.
            f.configure(false, 0, false, false);
            if (BaseInputConnection.getComposingSpanStart(f.field.getText()) != 0
                    || BaseInputConnection.getComposingSpanEnd(f.field.getText()) != 1) {
                throw new AssertionError("reconfigure cleared composing span on API 37 single-line field");
            }
            if (f.field.singleLineCalls != singleBefore || f.field.setFiltersCalls != filtersBefore
                    || f.field.setSelectionCalls != selBefore) {
                throw new AssertionError("reconfigure redundantly reset field: singleLine="
                        + (f.field.singleLineCalls - singleBefore)
                        + " filters=" + (f.field.setFiltersCalls - filtersBefore)
                        + " selection=" + (f.field.setSelectionCalls - selBefore));
            }
            boolean hasSystemLength = false;
            for (InputFilter filter : f.field.getFilters()) {
                if (filter instanceof InputFilter.LengthFilter && ((InputFilter.LengthFilter) filter).max == 5000) {
                    hasSystemLength = true;
                }
            }
            if (!hasSystemLength) {
                throw new AssertionError("configure with maxLength=0 stripped the system single-line LengthFilter");
            }
            f.ic.setComposingText("ni", 1);
            expectText("compose-after-reconfigure", f.field, "ni");
        }

        // 8. Setting, updating and clearing app maxLength preserves system filters.
        {
            Fixture f = new Fixture(false);
            f.configure(false, 20, false, false);
            if (f.field.getFilters().length != 2) {
                throw new AssertionError("maxLength=20 filters = " + f.field.getFilters().length + ", want 2");
            }
            f.configure(false, 50, false, false);
            if (f.field.getFilters().length != 2
                    || ((InputFilter.LengthFilter) f.field.getFilters()[1]).max != 50) {
                throw new AssertionError("maxLength=50 did not replace app LengthFilter");
            }
            f.configure(false, 0, false, false);
            if (f.field.getFilters().length != 1
                    || ((InputFilter.LengthFilter) f.field.getFilters()[0]).max != 5000) {
                throw new AssertionError("maxLength=0 did not preserve system LengthFilter");
            }
        }

        // 9. Focused setValue edits Editable in place inside balanced beginBatchEdit/endBatchEdit
        // without calling setText, applies getFilters() during replace and restores original
        // editable filters afterward, updates known, clamps selection to post-filter length(),
        // and emits no EVENT_CHANGE_TEXT.
        {
            Fixture f = new Fixture(false);
            f.field.notifyWatcherOnReplace = true;
            f.field.setValue("12345", f.field.count);
            f.field.setSelection(4); // not at end (4 < 5), exceeds post-filter length 3
            f.configure(false, 3, false, false);

            final int[] editableFilterCalls = new int[1];
            InputFilter editableOnly = (source, start, end, dest, dstart, dend) -> {
                editableFilterCalls[0]++;
                return "blocked";
            };
            InputFilter[] originalEditableFilters = new InputFilter[] {editableOnly};
            f.field.getText().setFilters(originalEditableFilters);

            int setTextBefore = f.field.setTextCalls;
            int replaceBefore = f.field.replaceCalls;
            int beginBefore = f.field.beginBatchEditCalls;
            int endBefore = f.field.endBatchEditCalls;
            List<String> eventsBefore = new ArrayList<>(f.events);

            f.field.setValue("abcdef", f.field.count);

            if (f.field.setTextCalls != setTextBefore) {
                throw new AssertionError("focused setValue unexpectedly called setText: "
                        + (f.field.setTextCalls - setTextBefore));
            }
            if (f.field.replaceCalls != replaceBefore + 1) {
                throw new AssertionError("focused setValue did not edit Editable in place: replaceCalls="
                        + (f.field.replaceCalls - replaceBefore));
            }
            if (f.field.beginBatchEditCalls != beginBefore + 1
                    || f.field.endBatchEditCalls != endBefore + 1
                    || f.field.batchEditDepth != 0
                    || f.field.lastReplaceBatchDepth != 1) {
                throw new AssertionError("focused setValue batch edit unbalanced: begin="
                        + (f.field.beginBatchEditCalls - beginBefore)
                        + " end=" + (f.field.endBatchEditCalls - endBefore)
                        + " depth=" + f.field.batchEditDepth
                        + " replaceDepth=" + f.field.lastReplaceBatchDepth);
            }
            if (editableFilterCalls[0] != 0) {
                throw new AssertionError("focused setValue ran original editable filter during replace");
            }
            if (f.field.getText().getFilters() != originalEditableFilters) {
                throw new AssertionError("focused setValue did not restore original editable filters");
            }
            expectText("focused-setValue-filtered", f.field, "abc");
            if (f.field.getSelectionStart() != 3 || f.field.getSelectionEnd() != 3) {
                throw new AssertionError("focused setValue selection = ("
                        + f.field.getSelectionStart() + ", " + f.field.getSelectionEnd()
                        + "), want (3, 3)");
            }
            if (!f.events.equals(eventsBefore)) {
                throw new AssertionError("focused setValue emitted unexpected events: " + f.events);
            }
            // known must match post-filter "abc" (not stale "12345" or unfiltered "abcdef"):
            // a subsequent watcher notification or blur must not emit EVENT_CHANGE_TEXT.
            f.field.notifyAfterTextChanged();
            if (!f.events.equals(eventsBefore)) {
                throw new AssertionError("watcher after focused setValue emitted spurious change: " + f.events);
            }
            f.field.clearFocus();
            List<String> wantAfterBlur = new ArrayList<>(eventsBefore);
            wantAfterBlur.add("blur");
            if (!f.events.equals(wantAfterBlur)) {
                throw new AssertionError("blur after focused setValue emitted unexpected events: " + f.events);
            }
        }

        // 10. Focused setValue with selection at end moves selection to post-filter length(),
        // and restores editable filters and batch-edit balance even if a field filter throws.
        {
            Fixture f = new Fixture(false);
            f.field.notifyWatcherOnReplace = true;
            f.configure(false, 4, false, false);
            f.field.setValue("hi", f.field.count); // selection at end (2 == 2)
            f.field.setValue("123456", f.field.count);
            expectText("focused-setValue-at-end", f.field, "1234");
            if (f.field.getSelectionStart() != 4 || f.field.getSelectionEnd() != 4) {
                throw new AssertionError("focused setValue atEnd selection = ("
                        + f.field.getSelectionStart() + ", " + f.field.getSelectionEnd()
                        + "), want (4, 4)");
            }
            expect("focused-setValue-at-end-events", f.events, "focus");

            InputFilter[] originalEditableFilters = new InputFilter[] {
                (source, start, end, dest, dstart, dend) -> null
            };
            f.field.getText().setFilters(originalEditableFilters);
            f.field.setFilters(new InputFilter[] {
                (source, start, end, dest, dstart, dend) -> {
                    throw new IllegalStateException("filter failure");
                }
            });
            boolean threw = false;
            try {
                f.field.setValue("boom", f.field.count);
            } catch (IllegalStateException expected) {
                threw = true;
            }
            if (!threw) {
                throw new AssertionError("expected filter exception to propagate");
            }
            if (f.field.getText().getFilters() != originalEditableFilters) {
                throw new AssertionError("focused setValue did not restore editable filters after exception");
            }
            if (f.field.batchEditDepth != 0
                    || f.field.beginBatchEditCalls != f.field.endBatchEditCalls) {
                throw new AssertionError("focused setValue left batch edit unbalanced after exception");
            }
            // applying must be cleared so subsequent user edits still report EVENT_CHANGE_TEXT.
            f.ic.commitText("!", 1);
            expect("after-filter-exception-user-edit", f.events, "focus", "change:1234!");
        }

        // 11. Unfocused setValue still calls setText inside balanced beginBatchEdit/endBatchEdit,
        // applies field filters, clamps selection to post-filter length(), updates known,
        // and emits no EVENT_CHANGE_TEXT.
        {
            Fixture f = new Fixture(false);
            f.field.notifyWatcherOnReplace = true;
            f.field.setValue("12345", f.field.count);
            f.field.setSelection(4);
            f.configure(false, 3, false, false);
            f.field.clearFocus();

            int setTextBefore = f.field.setTextCalls;
            int replaceBefore = f.field.replaceCalls;
            int beginBefore = f.field.beginBatchEditCalls;
            int endBefore = f.field.endBatchEditCalls;
            List<String> eventsBefore = new ArrayList<>(f.events);

            f.field.setValue("abcdef", f.field.count);

            if (f.field.setTextCalls != setTextBefore + 1) {
                throw new AssertionError("unfocused setValue did not call setText: "
                        + (f.field.setTextCalls - setTextBefore));
            }
            if (f.field.replaceCalls != replaceBefore) {
                throw new AssertionError("unfocused setValue unexpectedly edited Editable in place: "
                        + (f.field.replaceCalls - replaceBefore));
            }
            if (f.field.beginBatchEditCalls != beginBefore + 1
                    || f.field.endBatchEditCalls != endBefore + 1
                    || f.field.batchEditDepth != 0) {
                throw new AssertionError("unfocused setValue batch edit unbalanced: begin="
                        + (f.field.beginBatchEditCalls - beginBefore)
                        + " end=" + (f.field.endBatchEditCalls - endBefore)
                        + " depth=" + f.field.batchEditDepth);
            }
            expectText("unfocused-setValue-filtered", f.field, "abc");
            if (f.field.getSelectionStart() != 3 || f.field.getSelectionEnd() != 3) {
                throw new AssertionError("unfocused setValue selection = ("
                        + f.field.getSelectionStart() + ", " + f.field.getSelectionEnd()
                        + "), want (3, 3)");
            }
            if (!f.events.equals(eventsBefore)) {
                throw new AssertionError("unfocused setValue emitted unexpected events: " + f.events);
            }
            f.field.notifyAfterTextChanged();
            if (!f.events.equals(eventsBefore)) {
                throw new AssertionError("watcher after unfocused setValue emitted spurious change: " + f.events);
            }
        }
    }
}
