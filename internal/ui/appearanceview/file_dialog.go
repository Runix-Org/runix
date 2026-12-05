package appearanceview

import (
	"path/filepath"
	"runtime"

	qt "github.com/mappu/miqt/qt6"
	"runix/internal/appearance"
	"runix/internal/theme"
)

func (a *Adapter) openExportDialog(slot theme.Appearance, selectedID string) bool {
	if a.stopped || a.mutationBusy || a.exportDialogVisible {
		return false
	}
	options, retained := a.lightThemes, a.lightSelected
	if slot == theme.Dark {
		options, retained = a.darkThemes, a.darkSelected
	} else if slot != theme.Light {
		return false
	}
	if selectedID == "" {
		if slot == theme.Light {
			selectedID = a.confirmed.Preferences.LightID
		} else {
			selectedID = a.confirmed.Preferences.DarkID
		}
	}
	selected := optionByID(options, selectedID, retained)
	if selected == nil || selected.Appearance != slot {
		return false
	}
	a.mutationBusy = true
	a.operationID++
	a.operationError = ""
	a.publish()
	a.startMutation(a.operationID, "prepare_export", appearance.Preferences{}, slot, selectedID, "")
	return true
}

func (a *Adapter) showExportDialog(slot theme.Appearance, selectedID string) {
	a.createExportDialog()
	parent := qt.QGuiApplication_FocusWindow()
	dialog := a.exportDialog
	a.exportAppearance, a.exportID = slot, selectedID
	a.exportDirectory = a.directory
	filename := filepath.Base(selectedID)
	a.exportFile = filepath.Join(a.directory, filename)
	dialog.SetDirectory(a.directory)
	dialog.SelectFile(filename)
	dialog.WinId()
	dialog.WindowHandle().SetTransientParent(parent)
	if parent == nil {
		dialog.SetWindowModality(qt.ApplicationModal)
	} else {
		dialog.SetWindowModality(qt.WindowModal)
	}
	a.exportDialogVisible = true
	a.publish()
	dialog.Show()
}

func (a *Adapter) createExportDialog() {
	if a.exportDialog != nil {
		runtime.SetFinalizer(a.exportDialog, nil)
		a.exportDialog.Delete()
	}
	dialog := qt.NewQFileDialog6(nil, "Export selected theme", a.directory, "JSON files (*.json)")
	dialog.SetProperty("objectName", qt.NewQVariant14("appearance-export-dialog"))
	dialog.SetAcceptMode(qt.QFileDialog__AcceptSave)
	dialog.SetFileMode(qt.QFileDialog__AnyFile)
	dialog.SetDefaultSuffix("json")
	dialog.OnFinished(a.finishExportDialog)
	dialog.OnDirectoryEntered(func(directory string) {
		if !a.stopped && a.exportDialogVisible {
			a.exportDirectory = directory
			a.publish()
		}
	})
	dialog.OnCurrentChanged(func(path string) {
		if !a.stopped && a.exportDialogVisible {
			a.exportFile = path
			a.publish()
		}
	})
	a.exportDialog = dialog
}

func (a *Adapter) finishExportDialog(result int) {
	if a.stopped {
		return
	}
	a.exportDialogVisible = false
	if result != int(qt.QDialog__Accepted) {
		a.publish()
		return
	}
	files := a.exportDialog.SelectedFiles()
	a.exportFile = ""
	if len(files) > 0 {
		a.exportFile = files[0]
	}
	a.mutationBusy = true
	a.operationID++
	a.operationError = ""
	a.publish()
	a.startMutation(a.operationID, "export", appearance.Preferences{},
		a.exportAppearance, a.exportID, a.exportFile)
}
