package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func readTree(t *testing.T, p place, nodes string) *observation {
	t.Helper()
	doc := &uiDoc{}
	if err := json.Unmarshal([]byte(`{"nodes":[`+nodes+`]}`), doc); err != nil {
		t.Fatal(err)
	}
	return p.read(doc)
}

// told is each control as "kind label", with why it is refused.
func told(o *observation) (all []string) {
	for _, c := range o.Controls {
		s := c.Kind + " " + c.Label
		if c.Refuse != "" {
			s += " (" + c.Refuse + ")"
		}
		all = append(all, s)
	}
	return all
}

func want(t *testing.T, o *observation, controller string, controls ...string) {
	t.Helper()
	if o.Controller != controller {
		t.Errorf("controller %q, want %q", o.Controller, controller)
	}
	if got := told(o); !slices.Equal(got, controls) {
		t.Errorf("controls %q, want %q", got, controls)
	}
}

var iPhone = place{width: 1170, height: 2532}

func iosApp(children string) string {
	return `{"class":"Application","text":"Shop","bounds":[0,0,1170,2532],"children":[` + children + `]}`
}

func TestReadingAnIOSScreen(t *testing.T) {
	o := readTree(t, iPhone, iosApp(`
		{"class":"Heading","text":"Cart 3","bounds":[500,176,660,238]},
		{"class":"Button","text":"Pay","id":"payButton","bounds":[60,300,1110,420],"clickable":true},
		{"class":"Button","text":"Greyed out","bounds":[60,440,1110,560],"clickable":true,"disabled":true},
		{"class":"Button","text":"Underneath","bounds":[60,580,1110,700],"clickable":true,"occluded":true},
		{"class":"CheckBox","text":"Gift","bounds":[60,720,1110,840],"clickable":true,"checkable":true},
		{"class":"TextField","text":"Code","bounds":[60,860,1110,980],"clickable":true},
		{"class":"Link","text":"Terms","bounds":[60,1000,1110,1120],"clickable":true},
		{"class":"Group","id":"summary","bounds":[60,1140,1110,1260],"clickable":true,"children":[{"class":"StaticText","text":"Total","value":"$4","bounds":[70,1150,300,1200]}]},
		{"class":"Button","text":"Further down","bounds":[60,2600,1110,2700],"clickable":true}`))
	want(t, o, "Cart 0", "view Pay", "switch Gift", "view Code (text field)", "view Terms (link)", "view Total", "scroll ")
	if o.IsAlert || !slices.Contains(o.Visible, "Cart 3") || slices.Contains(o.Visible, "payButton") {
		t.Errorf("alert %v, visible %q", o.IsAlert, o.Visible)
	}
	if c := o.Controls[4]; c.Spoken != "Total, $4" || !slices.Contains(c.IDs, "summary") {
		t.Errorf("what is inside a control: %q %q", c.Spoken, c.IDs)
	}
}

// A settings row takes the tap and the switch in it only shows the state. A
// switch that takes its own taps leaves the row free to open a page.
func TestARowThatFlipsItsSwitchIsASwitch(t *testing.T) {
	p := place{android: true, activity: "com.shop.SettingsActivity", width: 1080, height: 2400}
	o := readTree(t, p, `{"class":"FrameLayout","bounds":[0,0,1080,2400],"children":[
		{"class":"LinearLayout","bounds":[0,300,1080,500],"clickable":true,"children":[
			{"class":"TextView","text":"Sync","bounds":[60,340,400,400]},
			{"class":"LinearLayout","bounds":[880,340,1040,460],"children":[
				{"class":"Switch","bounds":[880,340,1040,460],"checkable":true}]}]},
		{"class":"LinearLayout","bounds":[0,500,1080,700],"clickable":true,"children":[
			{"class":"TextView","text":"Wi-Fi","bounds":[60,540,400,600]},
			{"class":"Switch","text":"Use Wi-Fi","bounds":[880,540,1040,660],"clickable":true,"checkable":true}]}]}`)
	want(t, o, "SettingsActivity", "switch Sync", "view Wi-Fi", "switch Use Wi-Fi")
}

func TestWhatIsOnTopGetsThePress(t *testing.T) {
	o := readTree(t, iPhone, iosApp(`
		{"class":"Heading","text":"Home","bounds":[500,176,660,238]},
		{"class":"Button","text":"Card","bounds":[60,300,1110,600],"clickable":true},
		{"class":"Button","text":"Buy now","bounds":[300,400,900,500],"clickable":true},
		{"class":"CheckBox","text":"Sync","bounds":[60,700,300,800],"clickable":true,"checkable":true}`))
	want(t, o, "Home", "view Buy now", "switch Sync")
}

func TestAWebPageIsLeftAlone(t *testing.T) {
	o := readTree(t, iPhone, iosApp(`
		{"class":"Heading","text":"Home","bounds":[500,176,660,238],"occluded":true},
		{"class":"Button","text":"Last row","bounds":[60,2300,1110,2400],"clickable":true,"occluded":true},
		{"class":"Group","text":"Example Domain","bounds":[0,141,1170,2826],"children":[
			{"class":"Button","text":"Subscribe","bounds":[60,900,1110,1000],"clickable":true},
			{"class":"Link","text":"Learn more","bounds":[60,2658,1110,2721],"clickable":true}]}`))
	want(t, o, "untitled", "view Subscribe (web page)")
}

func TestOnlyTheWayOutOfAnAlertIsPressed(t *testing.T) {
	o := readTree(t, iPhone, iosApp(`{"class":"Group","bounds":[195,1000,975,1500],"children":[
		{"class":"StaticText","text":"Remove account?","bounds":[260,1060,910,1120]},
		{"class":"Button","text":"Yes","bounds":[200,1300,585,1430],"clickable":true},
		{"class":"Button","text":"Never mind","bounds":[585,1300,970,1430],"clickable":true}]}`))
	want(t, o, "alert Remove account?", "view Yes (alert)", "view Never mind")
	o = readTree(t, iPhone, iosApp(`
		{"class":"StaticText","text":"Saved","bounds":[260,1060,910,1120]},
		{"class":"Button","text":"Great","bounds":[200,1300,970,1430],"clickable":true}`))
	want(t, o, "alert Saved", "view Great")
}

func TestTheKeyboardIsNotPressed(t *testing.T) {
	o := readTree(t, iPhone, iosApp(`
		{"class":"Heading","text":"Search","bounds":[500,176,660,238]},
		{"class":"SearchField","text":"","bounds":[60,300,900,400],"focused":true,"clickable":true},
		{"class":"Button","text":"Clear","bounds":[920,300,1110,400],"clickable":true},
		{"class":"Button","text":"q","bounds":[10,1700,120,1840],"clickable":true}`))
	want(t, o, "Search", "view  (text field)", "view Clear")
}

func TestIOSKeyboardWithoutFocusedField(t *testing.T) {
	const search = `
		{"class":"Heading","text":"Search","bounds":[500,176,660,238]},
		{"class":"SearchField","bounds":[60,300,900,400],"clickable":true},
		{"class":"Button","text":"Cancel","bounds":[920,300,1110,400],"clickable":true},`
	const emoji = `{"class":"Button","text":"Emoji","bounds":[25,2327,230,2533],"clickable":true}`
	const face = `{"class":"Button","text":"😜","bounds":[720,1848,816,1944],"clickable":true}`

	t.Run("letters", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+`
			{"class":"Button","text":"q","bounds":[10,1700,120,1840],"clickable":true},
			{"class":"Button","id":"delete","bounds":[995,2020,1170,2180],"clickable":true},
			{"class":"Button","id":"space","bounds":[300,2180,860,2320],"clickable":true},
			{"class":"Button","text":"Search","bounds":[870,2180,1170,2320],"clickable":true},`+emoji))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("emoji", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+face+`,
			{"class":"Button","text":"ABC","id":"nextKeyboard","bounds":[25,2327,230,2533],"clickable":true},
			{"class":"Button","text":"Further down","bounds":[60,2600,1110,2700],"clickable":true}`))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("keyboard covers another button", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+`
			{"class":"Button","text":"Behind","bounds":[380,1400,710,1500],"clickable":true},
			{"class":"Keyboard","bounds":[0,1350,1170,2532],"children":[`+face+`]}`))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("floating keyboard without an input", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(`
			{"class":"Heading","text":"Home","bounds":[500,176,660,238]},
			{"class":"Button","text":"Help","bounds":[60,1750,360,1970],"clickable":true},
			{"class":"Keyboard","bounds":[500,1200,1170,2300],"children":[`+face+`,
				{"class":"Button","text":"Preview","bounds":[540,1060,690,1180],"clickable":true}]}`))
		want(t, o, "Home", "view Help")
	})
	for _, grid := range []struct{ name, labels, extra string }{
		{"emoji grid with a delete key", "🙂🙃😁😂😃😄", face},
		{"letters with shift and delete", "qwerty", `{"class":"Button","id":"shift","bounds":[10,2020,180,2180],"clickable":true}`},
	} {
		t.Run(grid.name, func(t *testing.T) {
			keys := []string{grid.extra, `{"class":"Button","id":"delete","bounds":[995,2020,1170,2180],"clickable":true}`}
			for i, r := range []rune(grid.labels) {
				x := 100 * i
				keys = append(keys, fmt.Sprintf(`{"class":"Button","text":"%c","bounds":[%d,1848,%d,1944],"clickable":true}`, r, x, x+96))
			}
			o := readTree(t, iPhone, iosApp(search+strings.Join(keys, ",")))
			want(t, o, "Search", "view  (text field)", "view Cancel")
		})
	}
	t.Run("number pad", func(t *testing.T) {
		keys := search
		for i, r := range "1234567890" {
			x, y := i%3*390, 1500+i/3*230
			if r == '0' {
				x = 390
			}
			keys += fmt.Sprintf(`{"class":"Button","text":"%c","bounds":[%d,%d,%d,%d],"clickable":true},`, r, x, y, x+380, y+220)
		}
		o := readTree(t, iPhone, iosApp(keys+`
			{"class":"Button","id":"delete","bounds":[780,2190,1160,2410],"clickable":true}`))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("buttons below the keyboard", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+`
			{"class":"Keyboard","bounds":[0,1500,1170,2320],"children":[`+face+`]},
			{"class":"Button","text":"ABC","id":"nextKeyboard","bounds":[25,2327,230,2533],"clickable":true},
			{"class":"Button","text":"Dictate","id":"dictation","bounds":[940,2327,1150,2533],"clickable":true}`))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("key without a keyboard node", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+`
			{"class":"Key","text":"q","bounds":[10,1700,120,1840],"clickable":true},
			{"class":"Button","text":"Return","bounds":[870,2180,1170,2320],"clickable":true}`))
		want(t, o, "Search", "view  (text field)", "view Cancel")
	})
	t.Run("ordinary buttons", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(search+emoji+","+face+`,
			{"class":"Button","text":"Delete","id":"delete","bounds":[995,2020,1170,2180],"clickable":true},
			{"class":"Keyboard","bounds":[0,1350,1170,2532],"occluded":true}`))
		want(t, o, "Search", "view  (text field)", "view Cancel", "view Emoji", "view 😜", "view Delete")
	})
}

func TestIOSButtonsBesideDelete(t *testing.T) {
	const actions = `
		{"class":"Button","text":"Delete","id":"delete","bounds":[995,2020,1170,2180],"clickable":true},
		{"class":"Button","text":"Save","bounds":[300,2180,860,2320],"clickable":true},
		{"class":"Button","text":"Further down","bounds":[60,2600,1110,2700],"clickable":true}`
	const title = `{"class":"Heading","text":"Schedule","bounds":[500,176,660,238]},`
	t.Run("days", func(t *testing.T) {
		rows := title
		for day := 1; day <= 7; day++ {
			x := day * 130
			rows += fmt.Sprintf(`{"class":"Button","text":"%d","bounds":[%d,1848,%d,1944],"clickable":true},`, day, x, x+96)
		}
		o := readTree(t, iPhone, iosApp(rows+actions))
		want(t, o, "Schedule", "view 1", "view 2", "view 3", "view 4", "view 5", "view 6", "view 7", "view Delete", "view Save", "scroll ")
	})
	t.Run("shift", func(t *testing.T) {
		o := readTree(t, iPhone, iosApp(title+`
			{"class":"Button","text":"Shift","id":"shift","bounds":[10,2020,180,2180],"clickable":true},`+actions))
		want(t, o, "Schedule", "view Shift", "view Delete", "view Save", "scroll ")
	})
}

func TestReadingAnAndroidScreen(t *testing.T) {
	p := place{android: true, activity: "com.shop.CartActivity", width: 1080, height: 2400, root: "HomeActivity Home"}
	o := readTree(t, p, `{"class":"FrameLayout","bounds":[0,0,1080,2400],"children":[
		{"class":"TextView","text":"Cart","bounds":[60,140,400,220]},
		{"class":"ScrollView","id":"com.shop:id/rows","scrollable":true,"scrollForward":true,"bounds":[0,300,1080,2400],"children":[
			{"class":"Button","text":"Pay","bounds":[0,300,1080,420],"clickable":true},
			{"class":"EditText","text":"Code","bounds":[0,440,1080,560],"clickable":true},
			{"class":"Switch","text":"Gift","bounds":[0,580,1080,700],"clickable":true,"checkable":true}]}]}`)
	want(t, o, "CartActivity Cart", "view Pay", "view Code (text field)", "switch Gift", "scroll ", "back Back")
	if name := o.Controls[3].Name; name != "SCROLL|ScrollView at Pay#1" {
		t.Errorf("a list goes by its first row, not %q", name)
	}
	if !slices.Contains(o.Visible, "com.shop.CartActivity") {
		t.Errorf("visible %q", o.Visible)
	}
	if p.root = o.Controller; slices.Contains(told(readTree(t, p, `{"class":"TextView","text":"Cart","bounds":[60,140,400,220]}`)), "back Back") {
		t.Error("Back on the first screen leaves the app")
	}
}

func TestARowCutOffByItsListIsNotPressed(t *testing.T) {
	p := place{android: true, activity: "com.shop.ListActivity", width: 1080, height: 2400}
	text := func(s string, top int) string {
		return fmt.Sprintf(`{"class":"TextView","text":%q,"bounds":[0,%d,900,%d]}`, s, top, top+40)
	}
	row := func(top, bottom int, texts ...string) string {
		return fmt.Sprintf(`{"class":"Row","clickable":true,"bounds":[0,%d,1080,%d],"children":[%s]}`, top, bottom, strings.Join(texts, ","))
	}
	list := func(back, forward bool, rows ...string) string {
		return fmt.Sprintf(`{"class":"ListView","scrollable":true,"scrollBackward":%v,"scrollForward":%v,"bounds":[0,300,1080,2400],"children":[%s]}`,
			back, forward, strings.Join(rows, ","))
	}
	whole := row(400, 520, text("Name", 410), text("Change it", 460))
	button := `{"class":"Button","text":"Own text","clickable":true,"bounds":[0,2300,1080,2400]}`
	for _, c := range []struct {
		what, tree string
		want       []string
	}{
		{"a title above the edge", list(true, false, row(300, 360, text("For good", 310)), whole), []string{"view For good (cut off)", "view Name"}},
		{"a subtitle below the edge", list(false, true, whole, row(2340, 2400, text("Delete", 2350))), []string{"view Name", "view Delete (cut off)", "scroll "}},
		{"no text in sight", list(true, false, row(300, 310), whole), []string{"view  (cut off)", "view Name"}},
		{"no whole row to compare with", list(true, false, row(300, 360, text("For good", 310))), []string{"view For good (cut off)"}},
		{"all its text in sight", list(true, false, row(300, 400, text("Phone", 300), text("Change it", 350)), whole), []string{"view Phone", "view Name"}},
		{"a list at its top", list(false, false, row(300, 360, text("Phone", 310)), whole), []string{"view Phone", "view Name"}},
		{"text of its own", list(false, true, whole, button), []string{"view Name", "view Own text", "scroll "}},
	} {
		if got := told(readTree(t, p, c.tree)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

func TestAnAndroidDialog(t *testing.T) {
	p := place{android: true, activity: "a.b.HomeActivity", width: 1080, height: 2400, root: "HomeActivity Home"}
	o := readTree(t, p, `{"class":"FrameLayout","bounds":[80,1000,1000,1500],"children":[
		{"class":"TextView","id":"android:id/alertTitle","text":"Remove account?","bounds":[140,1050,900,1120]},
		{"class":"Button","text":"CANCEL","bounds":[500,1350,700,1450],"clickable":true},
		{"class":"Button","text":"YES","bounds":[720,1350,900,1450],"clickable":true}]}`)
	want(t, o, "HomeActivity alert Remove account?", "view CANCEL", "view YES (alert)", "back Back")
}

func TestSteadyNames(t *testing.T) {
	if a, b := steady("12  items"), steady("7 items"); a != b {
		t.Errorf("%q and %q", a, b)
	}
	if n := len([]rune(steady(strings.Repeat("é", 200)))); n != 60 {
		t.Errorf("%d characters", n)
	}
}
