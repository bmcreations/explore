package main

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// uiNode and uiDoc are loupe's /api/ui, and what the Android library sends: the
// accessibility tree of what is in front, in device pixels, parents before
// children and what is on top last.
type uiNode struct {
	Class         string   `json:"class"`
	ID            string   `json:"id"`
	Text          string   `json:"text"`
	Desc          string   `json:"desc"`
	Value         string   `json:"value"`
	Bounds        [4]int   `json:"bounds"` // left, top, right, bottom
	Clickable     bool     `json:"clickable"`
	Scrollable    bool     `json:"scrollable"`
	ScrollForward *bool    `json:"scrollForward"` // Android only, as is the next
	ScrollBack    *bool    `json:"scrollBackward"`
	Checkable     bool     `json:"checkable"`
	Checked       bool     `json:"checked"`
	Selected      bool     `json:"selected"`
	Focused       bool     `json:"focused"`
	Password      bool     `json:"password"`
	Disabled      bool     `json:"disabled"`
	Occluded      bool     `json:"occluded"` // simulators only
	Children      []uiNode `json:"children"`
}

type uiPrompt struct {
	ID         string   `json:"id"`
	Choices    []string `json:"choices"`
	AnsweredBy string   `json:"answeredBy"` // agent, person or rule
}

type uiDoc struct {
	Width  int       `json:"width"`
	Height int       `json:"height"`
	Nodes  []uiNode  `json:"nodes"`
	Prompt *uiPrompt `json:"prompt"`
}

func (n *uiNode) label() string {
	if t := strings.TrimSpace(n.Text); t != "" {
		return t
	}
	return strings.TrimSpace(n.Desc)
}

func (n *uiNode) has(x, y int) bool {
	b := n.Bounds
	return x >= b[0] && x < b[2] && y >= b[1] && y < b[3]
}

// input says whether pressing it brings up a keyboard.
func (n *uiNode) input() bool {
	switch n.Class {
	case "AutoCompleteTextView", "MultiAutoCompleteTextView", "TextField", "SecureTextField", "SearchField", "TextArea":
		return true
	}
	return n.Password || strings.HasSuffix(n.Class, "EditText")
}

// flips says whether pressing it can flip a switch: it is one, or it holds one
// that takes no taps of its own, as an Android settings row does.
func (n *uiNode) flips() bool {
	return n.Checkable || slices.ContainsFunc(n.Children, func(c uiNode) bool { return !c.Clickable && c.flips() })
}

// flat is a node with what it is inside of.
type flat struct {
	*uiNode
	index, depth      int
	inControl, inList bool // inside something clickable, or something that scrolls
	inWeb, inKeyboard bool
	list              *uiNode // the innermost thing around it that scrolls
}

// atEdge says whether its list can scroll on past the edge it touches, so that
// a part of it may be out of sight.
func (f flat) atEdge() bool {
	l := f.list
	return l.Bounds[1] >= f.Bounds[1] && l.ScrollBack != nil && *l.ScrollBack ||
		l.Bounds[3] <= f.Bounds[3] && l.ScrollForward != nil && *l.ScrollForward
}

// texts counts the texts inside a node.
func (n *uiNode) texts() (all int) {
	for i := range n.Children {
		if c := &n.Children[i]; c.label() != "" {
			all++
		}
		all += n.Children[i].texts()
	}
	return all
}

// isCutOff says whether a row may have more to say than the tree shows. Android
// leaves out text that is scrolled out of sight, and that may be the part that
// says what the row does. Whole rows of the same list tell how much there should
// be. A control's own text always stays.
func (f flat) isCutOff(all []flat) bool {
	if f.list == nil || f.label() != "" || !f.atEdge() {
		return false
	}
	most := 0
	for _, g := range all {
		if g.list == f.list && g.Clickable && !g.atEdge() && g.Bounds[0] == f.Bounds[0] && g.Bounds[2] == f.Bounds[2] {
			most = max(most, g.texts())
		}
	}
	n := f.texts()
	return n == 0 || most == 0 || n < most
}

// place is what a tree is read against: things one tree doesn't say.
type place struct {
	android  bool
	activity string // Android: the resumed activity
	width    int    // the whole screen; a dialog's tree is only as big as the dialog
	height   int
	root     string // the screen the app opened on; Back would leave the app there
}

var digits = regexp.MustCompile(`[0-9]+`)

// cutOff is why a row is not pressed for now: another part of it may say more.
const cutOff = "cut off"

// steady is a text without what tends to change in it: "3 items" and "4 items"
// are one screen's title.
func steady(s string) string {
	s = strings.Join(strings.Fields(digits.ReplaceAllString(s, "0")), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

// read turns a settled tree into the observation the iOS library would have
// sent. What a tree can't say stays out of it: no view controllers, and no
// telling a red alert button from another.
func (p place) read(doc *uiDoc) *observation {
	var all []flat
	var walk func(ns []uiNode, f flat)
	walk = func(ns []uiNode, parent flat) {
		for i := range ns {
			n := &ns[i]
			f := parent
			f.uiNode, f.index = n, len(all)
			f.inKeyboard = f.inKeyboard || !p.android && (n.Class == "Keyboard" || n.Class == "Key")
			all = append(all, f)
			in := f
			in.depth++
			in.inControl = f.inControl || n.Clickable
			in.inList = f.inList || n.Scrollable
			if n.Scrollable {
				in.list = n
			}
			in.inWeb = f.inWeb || n.Class == "WebView" || n.Class == "WebArea" || !p.android && page(n)
			walk(n.Children, in)
		}
	}
	walk(doc.Nodes, flat{})

	o := &observation{Active: true, Result: "ok"}
	var keyboards []*uiNode
	var shown []flat                // what can be seen
	typing, covered := false, false // by a web page
	for _, f := range all {
		b := f.Bounds
		if f.Occluded || b[0] >= b[2] || b[1] >= b[3] || b[3] <= 0 || b[1] >= p.height || b[2] <= 0 || b[0] >= p.width {
			continue
		}
		shown = append(shown, f)
		if f.inKeyboard && f.Class == "Keyboard" {
			keyboards = append(keyboards, f.uiNode)
		}
		typing = typing || f.Focused && f.input()
		o.Remote = o.Remote || !p.android && f.ID == "ActivityListView"
		covered = covered || !p.android && b[3]-b[1] > p.height/2 && page(f.uiNode)
	}
	p.alert(o, shown)
	p.name(o, shown)
	o.Sig = sigOf(shown, false)

	// Keep the focused-field cutoff even when the tree leaves out the keyboard.
	// Without focus, prefer its actual bounds when iOS supplies them.
	floor, top := p.height, p.height*58/100
	typing = typing || !p.android && len(keyboards) == 0 && flatKeyboard(shown, top)
	if typing {
		floor = top
	}
	seen := map[string]int{}
	numbered := func(name string) string {
		seen[name]++
		return fmt.Sprintf("%s#%d", name, seen[name])
	}
	below := false
	for _, f := range all {
		if f.inKeyboard || !f.Clickable || f.Disabled || f.Bounds[0] >= f.Bounds[2] || f.Bounds[1] >= f.Bounds[3] {
			continue
		}
		c := control{Kind: "view", Class: f.Class, ID: f.ID, Label: f.label(), node: f.index}
		inside(f.uiNode, &c)
		b := f.Bounds
		x, y := (b[0]+b[2])/2, (b[1]+b[3])/2
		if !p.android && !f.inWeb && x >= 0 && x < p.width && (y >= p.height || f.Occluded && y > p.height*4/5) {
			below = true
		}
		if f.Occluded || x < 0 || x >= p.width || y < 0 || y >= floor || !p.onTop(all, f, x, y) {
			continue
		}
		// iOS can put the keyboard switcher and dictation beside the
		// Keyboard node, just below its bounds.
		if len(keyboards) > 0 && (f.ID == "nextKeyboard" || f.ID == "dictation" ||
			slices.ContainsFunc(keyboards, func(k *uiNode) bool { return k.has(x, y) })) {
			continue
		}
		c.Frame = [4]float64{float64(b[0]), float64(b[1]), float64(b[2] - b[0]), float64(b[3] - b[1])}
		c.Name = numbered(f.Class + "|" + c.Label)
		switch {
		case f.inWeb:
			c.Refuse = "web page"
		case f.input():
			c.Refuse = "text field"
		case f.Class == "Link":
			c.Refuse = "link"
		case f.flips() || f.Class == "Slider" || f.Class == "SeekBar" || f.Class == "Incrementor":
			c.Kind = "switch"
		}
		if p.android && c.Refuse == "" && f.isCutOff(all) {
			c.Refuse = cutOff
		}
		o.Controls = append(o.Controls, c)
	}
	if o.IsAlert && len(o.Controls) > 1 {
		// Red buttons look like any other here, so only what backs out is pressed.
		for i := range o.Controls {
			if c := &o.Controls[i]; c.Refuse == "" && !dismissText.MatchString(c.Label) {
				c.Refuse = "alert"
			}
		}
	}
	if !o.IsAlert && !typing && len(keyboards) == 0 {
		p.scrolls(o, shown, below && !covered, numbered)
	}
	if p.android && p.root != "" && o.Controller != p.root {
		o.Controls = append(o.Controls, control{Name: "BACK", Kind: "back", Class: "BACK", Label: "Back"})
	}
	return o
}

// iOS can list the keys as ordinary buttons. A row of numbers next to
// Delete could be a date picker, so look for symbols or other keyboard keys.
func flatKeyboard(shown []flat, top int) bool {
	var del, space, shift bool
	symbols, letters := 0, 0
	numbers, rows := map[rune]bool{}, map[int]bool{}
	for _, f := range shown {
		if f.Class == "Key" {
			return true
		}
		if f.Class != "Button" || len(f.Children) != 0 || (f.Bounds[1]+f.Bounds[3])/2 < top {
			continue
		}
		switch f.ID {
		case "nextKeyboard":
			return true
		case "delete":
			del = true
		case "space":
			space = true
		case "shift":
			shift = true
		default:
			if label := []rune(f.label()); len(label) == 1 {
				switch {
				case unicode.Is(unicode.So, label[0]):
					symbols++
				case unicode.IsLetter(label[0]):
					letters++
				case unicode.IsDigit(label[0]):
					numbers[label[0]] = true
					rows[f.Bounds[1]] = true
				}
			}
		}
	}
	numberPad := len(numbers) == 10 && len(rows) == 4
	return del && (space || shift && letters >= 6 || symbols >= 6 || numberPad)
}

// page guesses whether an iOS node is a web page. The tree doesn't mark one, but
// it is a group named by the page's title with links in it.
func page(n *uiNode) bool {
	if n.Class != "Group" || n.label() == "" {
		return false
	}
	return slices.ContainsFunc(everything(&uiDoc{Nodes: n.Children}), func(f flat) bool { return f.Class == "Link" })
}

// onTop says whether a finger at x, y would press f. The last clickable node
// that holds the point is the one on top of the others.
func (p place) onTop(all []flat, f flat, x, y int) bool {
	for i := len(all) - 1; i >= 0; i-- {
		if g := all[i]; (g.Clickable || g.input()) && !g.Occluded && g.has(x, y) {
			return g.uiNode == f.uiNode
		}
	}
	return false
}

// inside fills in every text, identifier and class a control holds, and a
// label from the first text inside when it has none of its own.
func inside(n *uiNode, c *control) {
	var texts []string
	var walk func(*uiNode)
	walk = func(n *uiNode) {
		for _, t := range []string{n.Text, n.Desc, n.Value} {
			if t = strings.TrimSpace(t); t != "" && !slices.Contains(texts, t) {
				texts = append(texts, t)
			}
		}
		if n.ID != "" {
			c.IDs = append(c.IDs, n.ID)
		}
		if n.Class != "" && !slices.Contains(c.Classes, n.Class) {
			c.Classes = append(c.Classes, n.Class)
		}
		for i := range n.Children {
			if c.Label == "" {
				c.Label = n.Children[i].label()
			}
			walk(&n.Children[i])
		}
	}
	walk(n)
	c.Spoken = strings.Join(texts, ", ")
}

// alert decides whether an alert or a dialog is in front, and reads its text.
func (p place) alert(o *observation, shown []flat) {
	var said []string
	buttons, rest := 0, 0
	box := [4]int{p.width, p.height, 0, 0}
	named := false
	for _, f := range shown {
		_, id, _ := strings.Cut(f.ID, ":id/")
		named = named || id == "parentPanel" || id == "alertTitle"
		if f.Clickable {
			buttons++
		} else if t := f.label(); t != "" && !f.inControl && f.Class != "Application" {
			said = append(said, t)
		}
		if p.android || f.Class == "Application" || f.Class == "Group" || f.Class == "GenericElement" {
			continue
		}
		switch f.Class {
		case "StaticText", "Button", "TextField", "SecureTextField", "ScrollArea":
		default:
			rest++
		}
		b := f.Bounds
		box = [4]int{min(box[0], b[0]), min(box[1], b[1]), max(box[2], b[2]), max(box[3], b[3])}
	}
	if p.android {
		// A window that starts away from the corner is a dialog or a menu. Every
		// text in a menu is a row.
		b := [4]int{}
		if len(shown) > 0 {
			b = shown[0].Bounds
		}
		o.IsAlert = named || (b[0] > 0 || b[1] > 0) && len(said) > 0 && buttons > 0
	} else {
		w, h, mid := box[2]-box[0], box[3]-box[1], (box[0]+box[2])/2
		o.IsAlert = buttons > 0 && rest == 0 && w < p.width*85/100 && h < p.height*60/100 && abs(mid-p.width/2) < p.width/20
	}
	if o.IsAlert {
		o.Alert = strings.Join(said, " ")
	}
}

func abs(n int) int { return max(n, -n) }

// name says which screen this is. The app doesn't tell, so it goes by the
// title, and without one by the identifiers in the bars at the top and bottom.
// Visible gets everything an app file could know the screen by.
func (p place) name(o *observation, shown []flat) {
	title := ""
	var bars []string
	for _, f := range shown {
		mid, t := (f.Bounds[1]+f.Bounds[3])/2, f.label()
		top := mid < p.height/5
		head := f.Class == "Heading" || p.android && f.Class == "TextView" && !f.inControl && !f.inList && !f.Clickable
		if head && t != "" && (top || !p.android) {
			o.Visible = append(o.Visible, t)
			if top && title == "" {
				title = t
			}
		}
		if f.ID != "" && !f.Clickable && !f.inControl { // checkoutButton is not the checkout
			o.Visible = append(o.Visible, f.ID)
		}
		if id := digits.ReplaceAllString(f.ID, "0"); (mid < p.height*15/100 || mid > p.height*9/10) && !f.inList {
			if id != "" && !strings.HasPrefix(id, "android:id/") && !slices.Contains(bars, id) {
				bars = append(bars, id)
			}
			if f.Selected && t != "" {
				bars = append(bars, "="+t)
			}
		}
	}
	at := ""
	switch {
	case o.IsAlert:
		at = "alert " + steady(o.Alert)
	case title != "":
		at = steady(title)
	case len(bars) > 0:
		slices.Sort(bars)
		at = "(" + strings.Join(bars, " ") + ")"
		if r := []rune(at); len(r) > 120 {
			at = string(r[:100]) + " " + hash(at) + ")"
		}
	}
	if p.android {
		o.Visible = append(o.Visible, p.activity)
		at = strings.TrimSpace(p.activity[strings.LastIndexByte(p.activity, '.')+1:] + " " + at)
	}
	if o.Controller = at; at == "" {
		o.Controller = "untitled"
	}
}

// scrolls adds what a finger could scroll down. A list's page is known by the
// first text in it, so its name changes when it has moved.
func (p place) scrolls(o *observation, shown []flat, below bool, numbered func(string) string) {
	add := func(class, id string, node int, b [4]int) {
		first := ""
		for _, f := range shown {
			x, y := (f.Bounds[0]+f.Bounds[2])/2, (f.Bounds[1]+f.Bounds[3])/2
			if t := f.label(); t != "" && x >= b[0] && x < b[2] && y >= b[1] && y < b[3] && f.Class != "Application" && f.Class != "Heading" {
				first = t
				break
			}
		}
		o.Controls = append(o.Controls, control{Name: numbered("SCROLL|" + class + " at " + steady(first)), Kind: "scroll", Class: class, ID: id, node: node,
			Frame: [4]float64{float64(b[0]), float64(b[1]), float64(b[2] - b[0]), float64(b[3] - b[1])}})
	}
	if p.android {
		for _, f := range shown {
			if b := f.Bounds; f.Scrollable && !f.inWeb && f.ScrollForward != nil && *f.ScrollForward && b[3]-b[1] > p.height*3/10 {
				add(f.Class, f.ID, f.index, b)
			}
		}
	} else if below {
		add("screen", "", 0, [4]int{0, p.height * 15 / 100, p.width, p.height * 9 / 10})
	}
}

// sigOf names everything that can be seen, with where it is or without.
func sigOf(shown []flat, where bool) string {
	h := fnv.New64a()
	for _, f := range shown {
		fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%v%v%v%v\x00", f.depth, f.Class, f.ID, f.Text, f.Desc, f.Value, f.Checked, f.Selected, f.Focused, f.Disabled)
		if where {
			fmt.Fprint(h, f.Bounds, f.Occluded)
		}
	}
	return strconv.FormatUint(h.Sum64(), 16)
}

func hash(s string) string {
	h := fnv.New32a()
	h.Write([]byte(s))
	return strconv.FormatUint(uint64(h.Sum32()), 16)
}
