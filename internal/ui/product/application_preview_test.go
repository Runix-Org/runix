package product

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"
	"runix/internal/desktop"
	"runix/internal/ui/icons"
)

type applicationPreviewSuite struct{ suite.Suite }

func TestApplicationPreviewSuite(t *testing.T) {
	suite.Run(t, new(applicationPreviewSuite))
}

func (s *applicationPreviewSuite) TestProjectsSelectedAndFallbackMetadataLosslessly() {
	adapter := &applicationPreviewAdapter{icons: icons.New(nil, nil)}
	record := desktop.Record{
		ResolvedPath: "/resolved/app.desktop",
		Entry: desktop.Entry{
			Source:      desktop.Source{ID: "app.desktop", Path: "/applications/app.desktop"},
			Name:        desktop.Text{Base: "Base name", Selected: "Selected name"},
			GenericName: desktop.Text{Base: "Base type"},
			Comment:     desktop.Text{Base: "Base description", Selected: "Selected description"},
			Keywords:    desktop.TextList{Base: []string{"base", "shared"}, Selected: []string{"selected", "shared"}},
			Exec:        desktop.ExecValue{Raw: "run --arg=one\ntwo"}, Path: "/work", Terminal: true,
			DBusActivatable: true,
			Actions: []desktop.Action{
				{ID: "first", Name: desktop.Text{Base: "Action"}, Exec: desktop.ExecValue{Raw: "action --first"}},
				{ID: "second", Exec: desktop.ExecValue{Raw: "action --second"}},
			},
		},
	}
	preview := adapter.project(record)
	s.Equal("Selected name", preview.Title)
	s.Equal([]applicationPreviewField{
		{
			ID: "name", Label: "Name", Value: "Selected name", Section: "Description",
			CopyLabel: "Copy Application Name",
		},
		{
			ID: "generic-name", Label: "Generic Name", Value: "Base type", Section: "Description",
			CopyLabel: "Copy Generic Name",
		},
		{
			ID: "comment", Label: "Description", Value: "Selected description", Section: "Description",
			CopyLabel: "Copy Description",
		},
		{
			ID: "desktop-id", Label: "Desktop ID", Value: "app.desktop", Section: "Desktop Entry",
			CopyLabel: "Copy Desktop ID",
		},
		{
			ID: "source-path", Label: "Desktop File", Value: "/applications/app.desktop", Section: "Desktop Entry",
			CopyLabel: "Copy Desktop File Path",
		},
		{
			ID: "resolved-path", Label: "Resolved Path", Value: "/resolved/app.desktop", Section: "Desktop Entry",
			CopyLabel: "Copy Resolved Path",
		},
		{
			ID: "exec", Label: "Launch Command", Value: "run --arg=one\ntwo", Section: "Desktop Entry",
			CopyLabel: "Copy Launch Command",
		},
		{
			ID: "working-directory", Label: "Working Directory", Value: "/work", Section: "Desktop Entry",
			CopyLabel: "Copy Working Directory",
		},
		{
			ID: "terminal", Label: "Run in Terminal", Value: "Yes", Section: "Desktop Entry",
			CopyLabel: "Copy Run in Terminal",
		},
		{
			ID: "dbus", Label: "D-Bus Activation", Value: "Yes (used instead of Exec)", Section: "Desktop Entry",
			CopyLabel: "Copy D-Bus Activation",
		},
		{
			ID: "keywords", Label: "Keywords", Value: "selected, shared", Section: "Keywords",
			CopyLabel: "Copy Keywords",
		},
	}, preview.Fields)
	s.Len(preview.Actions, 2)
	s.Equal("second", preview.Actions[1].ID)
	s.Equal("action --second", preview.Actions[1].Exec)
	s.Equal("Name: Selected name\nGeneric Name: Base type\nDescription: Selected description\n\n"+
		"Desktop ID: app.desktop\nDesktop File: /applications/app.desktop\nResolved Path: /resolved/app.desktop\n"+
		"Launch Command: run --arg=one\ntwo\nWorking Directory: /work\nRun in Terminal: Yes\n"+
		"D-Bus Activation: Yes (used instead of Exec)\n\n"+
		"Desktop Action (first / Action):\nName: Action\nID: first\nExec: action --first\n\n"+
		"Desktop Action (second / ):\nID: second\nExec: action --second\n\nKeywords: selected, shared", preview.CopyAll)
}

func (s *applicationPreviewSuite) TestOmitsMissingValuesAndKeepsDuplicateSourceValues() {
	adapter := &applicationPreviewAdapter{icons: icons.New(nil, nil)}
	preview := adapter.project(desktop.Record{Entry: desktop.Entry{
		Name: desktop.Text{Base: "same"}, GenericName: desktop.Text{Base: "same"},
		Comment: desktop.Text{Base: "same"}, Keywords: desktop.TextList{Base: []string{"same", "same"}},
	}})
	s.Equal("same", preview.Title)
	s.Equal([]applicationPreviewField{
		{ID: "name", Label: "Name", Value: "same", Section: "Description", CopyLabel: "Copy Application Name"},
		{
			ID: "generic-name", Label: "Generic Name", Value: "same", Section: "Description",
			CopyLabel: "Copy Generic Name",
		},
		{ID: "comment", Label: "Description", Value: "same", Section: "Description", CopyLabel: "Copy Description"},
		{ID: "keywords", Label: "Keywords", Value: "same, same", Section: "Keywords", CopyLabel: "Copy Keywords"},
	}, preview.Fields)
	s.Equal("Name: same\nGeneric Name: same\nDescription: same\n\nKeywords: same, same", preview.CopyAll)
}

func (s *applicationPreviewSuite) TestCopyValueRejectsUnknownIDsAndPreservesOriginalStrings() {
	adapter := &applicationPreviewAdapter{preview: &applicationPreview{
		Fields:  []applicationPreviewField{{ID: "exec", Value: "line one\nline two"}},
		Actions: []applicationPreviewAction{{ID: "open", Name: "Open", Exec: "exec --literal"}},
		CopyAll: "all details",
	}}
	for id, expected := range map[string]string{
		"exec": "line one\nline two", "action:open:name": "Open",
		"action:open:id": "open", "action:open:exec": "exec --literal", "all": "all details",
	} {
		value, ok := adapter.copyValue(id)
		s.True(ok)
		s.Equal(expected, value)
	}
	_, ok := adapter.copyValue("missing")
	s.False(ok)
	_, ok = adapter.copyValue("action:open:unknown")
	s.False(ok)
}

func (s *applicationPreviewSuite) TestStaleCopyCommandIsRejected() {
	adapter := &applicationPreviewAdapter{
		sequence: 9,
		preview:  &applicationPreview{Fields: []applicationPreviewField{{ID: "name", Value: "current"}}},
	}
	s.False(adapter.command(applicationPreviewCommand{Action: "copy", ID: "name", Generation: 8}))
	s.False(adapter.command(applicationPreviewCommand{Action: "copy", ID: "missing", Generation: 9}))
}

func (s *applicationPreviewSuite) TestClipboardGUIThread() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"application-preview-clipboard-test", "-platform", "offscreen"})
	defer app.Delete()
	adapter := &applicationPreviewAdapter{
		sequence: 2,
		preview: &applicationPreview{Fields: []applicationPreviewField{{
			ID: "exec", Value: "command --flag\nsecond line",
		}}},
	}
	s.Require().True(adapter.command(applicationPreviewCommand{Action: "copy", ID: "exec", Generation: 2}))
	s.Equal("command --flag\nsecond line", qt.QGuiApplication_Clipboard().Text())
}
