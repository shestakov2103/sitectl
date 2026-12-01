package tui

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/shestakov2103/sitectl/internal/app"
)

// dialog is a window over the main screen; the windows stack, Esc closes the top one.
type dialog struct {
	name  string
	focus tview.Primitive
}

// push shows a window of w×h in the middle of the screen.
func (u *UI) push(p tview.Primitive, w, h int) {
	w, h = min(w, max(20, u.width-2)), min(h, max(5, u.height-2))
	if u.width == 0 {
		w, h = min(w, 118), min(h, 38)
	}
	frame := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).AddItem(p, h, 0, true).AddItem(nil, 0, 1, false), w, 0, true).
		AddItem(nil, 0, 1, false)
	name := fmt.Sprintf("dialog-%d", len(u.stack))
	u.stack = append(u.stack, dialog{name: name, focus: p})
	u.pages.AddPage(name, frame, true, true)
	u.tv.SetFocus(p)
}

// pop closes the top window and gives the focus back.
func (u *UI) pop() {
	if len(u.stack) == 0 {
		return
	}
	top := u.stack[len(u.stack)-1]
	u.stack = u.stack[:len(u.stack)-1]
	u.pages.RemovePage(top.name)
	if len(u.stack) > 0 {
		u.tv.SetFocus(u.stack[len(u.stack)-1].focus)
	} else {
		u.tv.SetFocus(u.table)
	}
}

// menuItem is one action of a menu; one without act is the heading of a group.
type menuItem struct {
	key   string
	label string
	act   func()
}

func heading(key string) menuItem { return menuItem{label: tr(key)} }

// showMenu shows a list of actions; an action runs by Enter or by its key.
func (u *UI) showMenu(title string, items []menuItem) {
	list := tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true).
		SetSelectedBackgroundColor(accent).SetSelectedTextColor(tcell.ColorBlack).
		SetShortcutColor(accent).SetMainTextColor(tcell.ColorDefault)
	list.SetBorder(true).SetTitle(" "+tview.Escape(title)+" ").SetBorderPadding(0, 0, 1, 1)
	width := len([]rune(title)) + 6
	headings := map[int]bool{}
	for i, it := range items {
		if it.act == nil {
			headings[i] = true
			list.AddItem("[gray::b]"+strings.ToUpper(tview.Escape(it.label))+"[-::-]", "", 0, nil)
			continue
		}
		var shortcut rune
		if len([]rune(it.key)) == 1 {
			shortcut = []rune(it.key)[0]
		}
		act := it.act
		list.AddItem(tview.Escape(it.label), "", shortcut, func() {
			u.pop()
			act()
		})
		width = max(width, len([]rune(it.label))+14) // "(k) " + borders and padding
	}
	// headings are skipped by the cursor, in the direction it moves
	last := 0
	skip := func(i int) {
		if !headings[i] {
			last = i
			return
		}
		next := i + 1
		if i < last {
			next = i - 1
		}
		if next < 0 {
			next = list.GetItemCount() - 1
		}
		if next >= list.GetItemCount() {
			next = 0
		}
		list.SetCurrentItem(next)
	}
	list.SetChangedFunc(func(i int, _, _ string, _ rune) { skip(i) })
	list.SetDoneFunc(u.pop)
	for i := range items {
		if !headings[i] {
			list.SetCurrentItem(i)
			last = i
			break
		}
	}
	u.push(list, width, len(items)+2)
}

// field is one value of a form: a text, a password or a choice of options.
type field struct {
	label    string
	value    string
	hint     string
	options  []string
	password bool
	width    int
	check    func(string) string // "" when the value is fine, else why not
}

// showForm asks for several values at once; submit gets them after every check passed.
func (u *UI) showForm(title, button string, fields []field, submit func(values []string)) {
	form := tview.NewForm().SetFieldBackgroundColor(fieldBg).SetFieldTextColor(tcell.ColorWhite).SetLabelColor(muted).
		// the button with the focus is the accent one, the other is gray: Tab shows where it is
		SetButtonStyle(tcell.StyleDefault.Background(fieldBg).Foreground(tcell.ColorWhite)).
		SetButtonActivatedStyle(tcell.StyleDefault.Background(accent).Foreground(tcell.ColorBlack).Bold(true))
	form.SetItemPadding(1)
	form.SetBackgroundColor(dialogBg)
	// the padding belongs to the parts that paint their background: a Flex leaves its own area unpainted
	form.SetBorderPadding(1, 0, 2, 2)
	width := 40
	var hints []string
	for _, f := range fields {
		w := f.width
		if w == 0 {
			w = 36
		}
		label := "  " + f.label
		switch {
		case len(f.options) > 0:
			idx := 0
			for i, o := range f.options {
				if o == f.value {
					idx = i
				}
			}
			dd := tview.NewDropDown().SetLabel(label).SetOptions(f.options, nil).SetCurrentOption(idx).
				// the field shows "php ▾"; in the open list the chosen option is the accent one
				SetTextOptions(" ", " ", " ", " ▾ ", "").
				SetListStyles(tcell.StyleDefault.Background(listBg).Foreground(tcell.ColorWhite),
					tcell.StyleDefault.Background(accent).Foreground(tcell.ColorBlack)).
				SetFocusedStyle(tcell.StyleDefault.Background(accent).Foreground(tcell.ColorBlack))
			form.AddFormItem(dd)
		case f.password:
			form.AddPasswordField(label, f.value, w, '•', nil)
		default:
			form.AddInputField(label, f.value, w, nil, nil)
		}
		markFocus(form.GetFormItem(form.GetFormItemCount()-1), f.label)
		width = max(width, len([]rune(f.label))+w+8)
		if f.hint != "" {
			if len(fields) == 1 {
				hints = append(hints, f.hint) // one field: the hint belongs to it, no name needed
			} else {
				hints = append(hints, f.label+": "+f.hint)
			}
		}
	}
	width = min(width, 100)
	// the hints wrap at the width of the window: count their lines
	noteLines := 1
	for _, h := range hints {
		noteLines += (len([]rune(h)) + width - 5) / (width - 4)
	}
	note := tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	note.SetBackgroundColor(dialogBg)
	note.SetBorderPadding(0, 0, 2, 2)
	note.SetText("[gray]" + tview.Escape(strings.Join(hints, "\n")) + "[-]")
	values := func() []string {
		var v []string
		for i := range fields {
			switch it := form.GetFormItem(i).(type) {
			case *tview.InputField:
				v = append(v, strings.TrimSpace(it.GetText()))
			case *tview.DropDown:
				_, o := it.GetCurrentOption()
				v = append(v, o)
			}
		}
		return v
	}
	send := func() {
		v := values()
		for i, f := range fields {
			if f.check != nil {
				if msg := f.check(v[i]); msg != "" {
					note.SetText("[red]" + tview.Escape(f.label+": "+msg) + "[-]")
					form.SetFocus(i)
					u.tv.SetFocus(form)
					return
				}
			}
		}
		u.pop()
		submit(v)
	}
	// closing without sending says so: otherwise it looks as if the action ran and did nothing
	cancel := func() {
		u.pop()
		u.flash("[yellow]" + tr("tui.cancelled", tview.Escape(title)) + "[-]")
	}
	form.AddButton(button, send)
	form.AddButton(tr("tui.cancel"), cancel)
	form.SetCancelFunc(cancel)
	// Enter in a text field sends the form, as people expect; Tab moves between the fields
	for i := range fields {
		if in, ok := form.GetFormItem(i).(*tview.InputField); ok {
			in.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
				if ev.Key() == tcell.KeyEnter {
					send()
					return nil
				}
				return ev
			})
		}
	}
	arrowsBetweenButtons(u, form)

	box := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(form, 0, 1, true).AddItem(note, noteLines, 0, false)
	box.SetBorder(true).SetTitle(" " + tview.Escape(title) + " ")
	u.push(box, width+4, len(fields)*2+noteLines+7)
	u.tv.SetFocus(form)
	u.stack[len(u.stack)-1].focus = form
}

// arrowsBetweenButtons lets ←→ move between the buttons of a form, as Tab does.
func arrowsBetweenButtons(u *UI, form *tview.Form) {
	items, n := form.GetFormItemCount(), form.GetButtonCount()
	for i := 0; i < n; i++ {
		i := i
		form.GetButton(i).SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
			next := i
			switch ev.Key() {
			case tcell.KeyLeft:
				next = (i - 1 + n) % n
			case tcell.KeyRight:
				next = (i + 1) % n
			default:
				return ev
			}
			form.SetFocus(items + next)
			u.tv.SetFocus(form)
			return nil
		})
	}
}

// markFocus puts "▸" and the accent color on the label of the field with the focus. The form sets the colors of
// every field on each draw, so the mark is in the label text itself.
func markFocus(item tview.FormItem, label string) {
	type labeled interface {
		SetFocusFunc(func()) *tview.Box
		SetBlurFunc(func()) *tview.Box
	}
	set := func(text string) {
		switch it := item.(type) {
		case *tview.InputField:
			it.SetLabel(text)
		case *tview.DropDown:
			it.SetLabel(text)
		}
	}
	if it, ok := item.(labeled); ok {
		it.SetFocusFunc(func() { set("[#5fafff::b]▸ " + tview.Escape(label) + "[-::-]") })
		it.SetBlurFunc(func() { set("  " + tview.Escape(label)) })
	}
}

// confirmWord asks to type a word before a dangerous action.
func (u *UI) confirmWord(title, warning, word string, act func()) {
	u.showForm(title, tr("tui.confirm"), []field{{
		label: tr("tui.confirm.type", word), hint: warning, width: max(16, len([]rune(word))+4),
		check: func(s string) string {
			if s != word {
				return tr("tui.confirm.mismatch", word)
			}
			return ""
		}}}, func([]string) { act() })
}

// showOutput shows the result of an action; then, if set, opens after it (a choice).
func (u *UI) showOutput(title, text string, failed bool, then func()) {
	tv := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetScrollable(true)
	tv.SetBackgroundColor(dialogBg)
	tv.SetBorderPadding(0, 0, 1, 1)
	tv.SetText(tview.Escape(strings.TrimRight(text, "\n")))
	hint := tr("tui.output.close")
	if then != nil {
		hint = tr("tui.output.next")
	}
	foot := tview.NewTextView().SetDynamicColors(true).SetText("[gray]" + hint + "[-]")
	foot.SetBackgroundColor(dialogBg)
	foot.SetBorderPadding(0, 0, 1, 1)
	box := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(tv, 0, 1, true).AddItem(foot, 1, 0, false)
	box.SetBackgroundColor(dialogBg)
	box.SetBorder(true).SetTitle(" " + tview.Escape(title) + " ")
	if failed {
		box.SetTitleColor(tcell.ColorRed).SetBorderColor(tcell.ColorRed)
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	width := 40
	for _, l := range lines {
		width = max(width, len([]rune(l))+6)
	}
	width = min(width, 110)
	// long lines wrap at the width of the window: count the lines on the screen
	height := 0
	for _, l := range lines {
		height += max(1, (len([]rune(l))+width-5)/(width-4))
	}
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEnter || ev.Key() == tcell.KeyEscape || ev.Rune() == 'q' {
			u.pop()
			if then != nil {
				then()
			}
			return nil
		}
		return ev
	})
	u.push(box, width, height+3)
}

// run starts an action in the background; its progress messages and result are shown when it ends. A short result
// is one line under the list, a long one (a password, the data of a database, an error) is a window.
func (u *UI) run(title string, reload bool, f func(a *app.App) (string, error)) {
	if u.busy != "" {
		return
	}
	u.busy = title
	u.flash("[yellow]⏳ " + tview.Escape(title) + "…[-]")
	a := *u.app
	go func() {
		var buf bytes.Buffer
		a.Out = &buf
		text, err := f(&a)
		out := strings.TrimSpace(buf.String())
		if text != "" {
			out = strings.TrimSpace(out + "\n" + text)
		}
		u.tv.QueueUpdateDraw(func() {
			u.busy = ""
			u.flash("")
			if reload {
				u.reload()
			}
			var lc *app.LocalChangesError
			switch {
			case errors.As(err, &lc):
				u.showOutput(title, strings.TrimSpace(out+"\n\n"+err.Error()), true, func() { u.deployChoice(lc.Slug) })
			case err != nil:
				u.showOutput(title, strings.TrimSpace(out+"\n\n"+tr("tui.error")+": "+err.Error()), true, nil)
			case strings.Count(out, "\n") < 2 && len([]rune(out)) < 150:
				if out == "" {
					out = tr("tui.done", title)
				}
				u.flash("[green]✓[-] " + tview.Escape(strings.ReplaceAll(out, "\n", " ")))
			default:
				u.showOutput(title, out, false, nil)
			}
		})
	}()
}
