package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestLoginLeftovers(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	library := filepath.Join(home, "Library")
	plist := func(relative, body string) {
		t.Helper()
		writeTestFile(t, filepath.Join(library, relative), `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`+body+`</dict></plist>`)
	}
	arguments := func(program string) string {
		return "<key>ProgramArguments</key><array><string>" + program + "</string><string>--flag</string></array>"
	}
	gone := filepath.Join(home, "Gone.app/helper")
	plist("LaunchAgents/com.example.gone.plist", arguments(gone))
	plist("LaunchAgents/com.example.program.plist", "<key>Program</key><string>"+gone+"</string>"+arguments("/bin/sh"))
	plist("LaunchAgents/com.example.works.plist", arguments("/bin/sh"))
	plist("LaunchAgents/com.example.relative.plist", arguments("open"))
	plist("LaunchAgents/com.example.unmounted.plist", arguments("/Volumes/wclean-unmounted/helper"))
	plist("LaunchAgents/com.example.empty.plist", "")
	plist("LaunchAgents/com.apple.example.plist", arguments(gone))
	// A working agent must not vouch for a folder sharing its name.
	writeTestFile(t, filepath.Join(library, "Application Support/works/data"), "keep")
	plist("Application Support/Figma/FigmaAgent.app/Contents/Info.plist", "<key>CFBundleIdentifier</key><string>com.figma.agent</string>")

	check := func(installed appInventory, want ...string) {
		t.Helper()
		result := scanLibrary(context.Background(), home, installed)
		got := map[string]bool{}
		for _, f := range result.Items {
			if f.Kind != "Leftover" {
				t.Fatalf("unexpected category: %+v", f)
			}
			if err := validateFinding(home, f); err != nil {
				t.Fatal(err)
			}
			got[filepath.Base(f.Path)] = true
		}
		for _, name := range want {
			if !got[name] {
				t.Fatalf("missing %s: %v", name, got)
			}
		}
		if len(got) != len(want) || len(result.Warnings) != 0 {
			t.Fatalf("got %v, want %v, warnings %v", got, want, result.Warnings)
		}
	}
	check(appInventory{}, "com.example.gone.plist", "com.example.program.plist", "Figma")
	check(appInventory{IDs: map[string]bool{"com.figma.desktop": true}}, "com.example.gone.plist", "com.example.program.plist")
	check(appInventory{Incomplete: true})
}

// Viber (com.viber.osx) keeps its data in ViberPC and a com.viber.ViberPC
// preference domain, so another ID from an installed vendor proves nothing.
func TestInstalledVendorKeepsNamedFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(home, "Library/Preferences/com.viber.ViberPC.plist"), "1")
	writeTestFile(t, filepath.Join(home, "Library/Application Support/ViberPC/data"), "12")
	if result := scanLibrary(context.Background(), home, appInventory{IDs: map[string]bool{"com.viber.osx": true}}); len(result.Items) != 0 {
		t.Fatalf("data of an installed vendor reported: %+v", result.Items)
	}
	if result := scanLibrary(context.Background(), home, appInventory{}); len(result.Items) != 2 {
		t.Fatalf("data of a removed vendor missed: %+v", result.Items)
	}
}

func TestWclean(t *testing.T) {
	home := t.TempDir()
	// macOS temp directories may themselves be reached through /var symlinks.
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	put := func(relative, content string) string {
		t.Helper()
		path := filepath.Join(home, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cache := put("Library/Caches/com.example.live/data", "12345")
	put("Library/Preferences/com.example.gone.plist", "1234")
	put("Library/Application Support/com.example.gone/data", "123")
	put("Library/Preferences/com.example.live.plist", "keep")
	put("Library/Preferences/com.apple.finder.plist", "keep")
	put("Library/Application Support/Human Name/data", "keep")
	put("Library/Preferences/org.ghostapp.plist", "1")
	put("Library/Application Support/ghostapp/data", "12")
	// No Application Support data vouches for these, so neither is reported.
	put("Library/Preferences/io.orphan.plist", "orphan preference domain")
	put("Library/Preferences/group.com.example.gone.plist", "shared app group")
	put("Library/Preferences/com.example.live.helper.plist", "helper of an installed app")
	outside := put("outside/data", "do not count")
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(cache), "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(home, "Library/Caches/redirect")); err != nil {
		t.Fatal(err)
	}
	result := scanLibrary(context.Background(), home, appInventory{IDs: map[string]bool{"com.example.live": true}})
	if len(result.Warnings) != 0 || len(result.Items) != 5 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	if result.Items[0].Size != 5 || result.Items[1].Size != 4 || result.Items[1].Kind != "Leftover" {
		t.Fatalf("wrong sizes or categories: %+v", result.Items)
	}
	if filepath.Base(result.Items[1].Path) != "com.example.gone.plist" {
		t.Fatalf("preference accompanying app data must survive: %+v", result.Items)
	}
	if filepath.Base(result.Items[3].Path) != "ghostapp" || result.Items[3].Kind != "Leftover" {
		t.Fatalf("human-named folder vouched for by org.ghostapp must be a leftover: %+v", result.Items)
	}
	if filepath.Base(result.Items[4].Path) != "org.ghostapp.plist" || result.Items[4].Kind != "Leftover" {
		t.Fatalf("two-component bundle ID must be a leftover: %+v", result.Items)
	}
	for _, f := range result.Items {
		if err := validateFinding(home, f); err != nil {
			t.Fatal(err)
		}
	}
	f := result.Items[1]
	if err := os.WriteFile(f.Path, []byte("changed contents"), 0600); err != nil {
		t.Fatal(err)
	}
	if validateFinding(home, f) == nil {
		t.Fatal("accepted changed file")
	}
	f = result.Items[0]
	f.Incomplete = true
	if validateFinding(home, f) == nil {
		t.Fatal("accepted partial scan")
	}
	f = result.Items[0]
	f.Path = outside
	if validateFinding(home, f) == nil {
		t.Fatal("accepted outside path")
	}
	f = result.Items[0]
	old := filepath.Dir(f.Path)
	if err := os.Rename(old, old+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old+"-old", old); err != nil {
		t.Fatal(err)
	}
	if validateFinding(home, f) == nil {
		t.Fatal("accepted symlinked parent")
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old+"-old", old); err != nil {
		t.Fatal(err)
	}
	partial := scanLibrary(context.Background(), home, appInventory{Incomplete: true})
	if len(partial.Items) != 1 || partial.Items[0].Kind != "Cache" {
		t.Fatal("incomplete inventory must suppress leftovers")
	}
	if strings.Contains(safe("bad\x1b[31m\nname"), "\x1b") {
		t.Fatal("terminal escape survived")
	}
	m := model{ctx: context.Background(), home: home, result: result, width: 90, height: 28}
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = updated.(model)
	if !m.confirm || m.busy {
		t.Fatal("delete must require confirmation")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(model)
	if m.confirm || m.busy {
		t.Fatal("Enter must cancel, not delete")
	}
	for _, size := range [][2]int{{48, 18}, {90, 28}, {150, 45}} {
		m.width, m.height = size[0], size[1]
		view := m.View()
		plain := ansi.Strip(view)
		if !strings.HasPrefix(plain, "  wclean") || strings.ContainsAny(plain, "▀▄") {
			t.Fatal("main header must be text-only")
		}
		if strings.Count(view, strings.Repeat("─", m.width-4)) != 3 {
			t.Fatal("expected three full-width section dividers")
		}
		if lines := strings.Count(view, "\n"); lines > m.height {
			t.Fatalf("view overflows: %d > %d", lines, m.height)
		}
	}
}
