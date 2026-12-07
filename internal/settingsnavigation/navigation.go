// Package settingsnavigation owns Qt-free settings route metadata and view state.
package settingsnavigation

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"runix/data/licenses"
)

// Page identifies a canonical settings category.
type Page string

const (
	General    Page = "general"
	Appearance Page = "appearance"
	Shortcut   Page = "shortcut"
	Network    Page = "network"
	Calculator Page = "calculator"
	Translator Page = "translator"
	Notes      Page = "notes"
	Storage    Page = "storage"
	About      Page = "about"
)

// Route identifies a page and, optionally, a nested object and setting anchor.
type Route struct {
	Page   Page   `json:"page"`
	Object string `json:"object,omitempty"`
	Anchor string `json:"anchor,omitempty"`
}

type Setting struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Keywords    []string `json:"keywords,omitempty"`
	Route       Route    `json:"route"`
}

// SearchResult is a safe settings-search destination.
type SearchResult struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Route       Route  `json:"route"`
}
type PageInfo struct {
	ID    Page   `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
}

var pages = []PageInfo{
	{General, "General", "settings"},
	{Appearance, "Appearance", "appearance"},
	{Shortcut, "Keyboard shortcut", "keyboard"},
	{Network, "Network", "network"},
	{Calculator, "Calculator", "calculator"},
	{Translator, "Translator", "translate"},
	{Notes, "Notes", "note"},
	{Storage, "Storage", "database"},
	{About, "About", "info"},
}

// Pages returns canonical page metadata in deterministic sidebar order.
func Pages() []PageInfo { return append([]PageInfo(nil), pages...) }

// Settings returns stable metadata for current real setting targets.
func Settings() []Setting {
	result := make([]Setting, len(settings))
	copy(result, settings)
	for i := range result {
		result[i].Keywords = slices.Clone(settings[i].Keywords)
	}
	return result
}

var settings = []Setting{
	{
		ID: "content-language", Label: "Content language", Category: "General",
		Description: "Choose the language for application names and descriptions; restart separately to apply",
		Keywords:    []string{"language", "content", "application names", "desktop", "язык", "названия", "перевод"},
		Route:       Route{Page: General, Anchor: "content-language"},
	},
	{
		ID: "formatting-locale", Label: "Formatting locale", Category: "General",
		Description: "Choose date, time and number formats; restart separately to apply",
		Keywords: []string{
			"locale", "region", "format", "date", "time", "number", "локаль", "формат", "даты", "время", "числа",
		},
		Route: Route{Page: General, Anchor: "formatting-locale"},
	},
	{
		ID: "login", Label: "Start at login", Description: "Open runix when you sign in", Category: "General",
		Keywords: []string{"startup", "autostart", "запуск", "автозапуск"},
		Route:    Route{Page: General, Anchor: "login"},
	},
	{
		ID: "launcher-layout", Label: "Launcher layout", Description: "Reset the launcher layout", Category: "General",
		Keywords: []string{"launcher", "layout", "сетка", "макет"},
		Route:    Route{Page: General, Anchor: "launcher-layout"},
	},
	{
		ID: "interface-scale", Label: "Interface scale",
		Description: "Change interface size; restart separately to apply a saved scale", Category: "Appearance",
		Keywords: []string{
			"scale", "size", "масштаб", "размер", "restart", "restart required", "перезапуск", "перезагрузка",
		},
		Route: Route{Page: Appearance, Anchor: "interface-scale"},
	},
	{
		ID: "appearance-mode", Label: "Theme mode",
		Description: "Use System, Light or Dark appearance", Category: "Appearance",
		Keywords: []string{"theme", "color", "тема", "цвет"},
		Route:    Route{Page: Appearance, Object: "themes", Anchor: "appearance-mode"},
	},
	{
		ID: "light-theme", Label: "Light theme", Description: "Choose the saved light theme", Category: "Appearance",
		Keywords: []string{"тема", "светлая"}, Route: Route{Page: Appearance, Object: "themes", Anchor: "light-theme"},
	},
	{
		ID: "dark-theme", Label: "Dark theme", Description: "Choose the saved dark theme", Category: "Appearance",
		Keywords: []string{"тема", "тёмная", "темная"},
		Route:    Route{Page: Appearance, Object: "themes", Anchor: "dark-theme"},
	},
	{
		ID: "improve-contrast", Label: "Improve contrast",
		Description: "Make text and indicators easier to see without changing backgrounds", Category: "Appearance",
		Keywords: []string{"contrast", "контраст"},
		Route:    Route{Page: Appearance, Object: "themes", Anchor: "improve-contrast"},
	},
	{
		ID: "background-mode", Label: "Use simulated background",
		Description: "Use a simulated background instead of the real desktop for better readability",
		Category:    "Appearance",
		Keywords: []string{
			"transparency", "transparent", "backdrop", "opaque window", "blur", "xray",
			"прозрачность", "прозрачный", "прозрачность фона", "фон", "обои",
		},
		Route: Route{Page: Appearance, Object: "themes", Anchor: "background-mode"},
	},
	{
		ID: "background-transparency", Label: "Window transparency",
		Description: "Set window transparency for simulated and desktop backgrounds", Category: "Appearance",
		Keywords: []string{
			"alpha", "opacity", "background transparency", "прозрачность окна", "прозрачность", "непрозрачность",
		},
		Route: Route{Page: Appearance, Anchor: "background-transparency"},
	},
	{
		ID: "tray-icon-color", Label: "Tray icon color",
		Description: "Choose the color style for the runix tray icon",
		Category:    "Appearance",
		Keywords:    []string{"tray", "icon", "color", "monochrome", "system tray", "панель", "значок", "цвет"},
		Route:       Route{Page: Appearance, Anchor: "tray-icon-color"},
	},
	{
		ID: "theme-directory", Label: "Theme files", Category: "Appearance",
		Description: "Open the folder for original theme JSON files",
		Keywords:    []string{"theme", "folder", "file", "json", "тема", "папка", "файл"},
		Route:       Route{Page: Appearance, Anchor: "theme-directory"},
	},
	{
		ID: "toggle-shortcut", Label: "Keyboard shortcut",
		Description: "View saved and effective shortcuts; record a preference, retry or configure system shortcuts",
		Category:    "Keyboard shortcut",
		Keywords: []string{
			"hotkey", "горячая клавиша", "сочетание", "remove shortcut", "check again",
			"проверить снова", "удалить сочетание",
			"preferred", "effective", "system shortcuts", "portal", "configure shortcuts", "системные сочетания",
		},
		Route: Route{Page: Shortcut, Anchor: "toggle-shortcut"},
	},
	{
		ID: "hotkey-assignments", Label: "Command hotkeys", Category: "Keyboard shortcut",
		Description: "View and assign hotkeys for supported runix commands; the desktop may choose the actual keys",
		Keywords: []string{
			"hotkey", "command", "assignment", "горячая клавиша", "команда", "system assignment", "preference",
		},
		Route: Route{Page: Shortcut, Anchor: "hotkey-assignments"},
	},
	{
		ID: "command-settings", Label: "Settings command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to open runix settings",
		Keywords:    []string{"settings", "hotkey", "команда настроек"},
		Route:       Route{Page: Shortcut, Anchor: "command-settings"},
	},
	{
		ID: "command-create-shortcut", Label: "Create shortcut command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to create a launcher shortcut",
		Keywords:    []string{"create shortcut", "hotkey"},
		Route:       Route{Page: Shortcut, Anchor: "command-create-shortcut"},
	},
	{
		ID: "command-notifications-history", Label: "Notification history command hotkey",
		Category:    "Keyboard shortcut",
		Description: "Assign a hotkey to open notification history",
		Keywords:    []string{"notifications", "history", "hotkey"},
		Route:       Route{Page: Shortcut, Anchor: "command-notifications-history"},
	},
	{
		ID: "command-translate", Label: "Translate command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to open Translate",
		Keywords:    []string{"translate", "translator", "hotkey", "перевод"},
		Route:       Route{Page: Shortcut, Anchor: "command-translate"},
	},
	{
		ID: "command-notes-search", Label: "Search Notes command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to search Notes",
		Keywords:    []string{"notes", "search", "hotkey", "заметки", "поиск заметок"},
		Route:       Route{Page: Shortcut, Anchor: "command-notes-search"},
	},
	{
		ID: "command-notes-create", Label: "Create Note command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to create a note",
		Keywords:    []string{"notes", "create", "new note", "hotkey", "создать заметку"},
		Route:       Route{Page: Shortcut, Anchor: "command-notes-create"},
	},
	{
		ID: "command-notes-open-last", Label: "Open Last Note command hotkey", Category: "Keyboard shortcut",
		Description: "Assign a hotkey to open the most recently opened note",
		Keywords:    []string{"notes", "recent", "last note", "hotkey", "последняя заметка"},
		Route:       Route{Page: Shortcut, Anchor: "command-notes-open-last"},
	},
	{
		ID: "default-browser", Label: "Default browser", Category: "General",
		Description: "Choose the default browser for runix. This does not change your system default.",
		Keywords:    []string{"browser", "браузер"}, Route: Route{Page: General, Anchor: "default-browser"},
	},
	{
		ID: "proxy-mode", Label: "Proxy mode",
		Description: "Choose how network traffic uses a proxy", Category: "Network",
		Keywords: []string{"proxy", "прокси"}, Route: Route{Page: Network, Anchor: "proxy-mode"},
	},
	{
		ID: "proxy-configure", Label: "Custom proxy",
		Description: "Configure the saved custom proxy profile", Category: "Network",
		Keywords: []string{
			"proxy", "прокси", "custom", "protocol", "host", "port", "профиль", "протокол", "узел", "порт",
			"secret storage", "secret service", "check secret storage",
			"хранилище секретов", "проверить хранилище секретов",
		},
		Route: Route{Page: Network, Anchor: "proxy-configure"},
	},
	{
		ID: "proxy-status", Label: "Proxy status",
		Description: "View proxy save and connection status, including secret-storage checks", Category: "Network",
		Keywords: []string{
			"proxy", "прокси", "connection", "подключение", "check secret storage",
			"secret service", "хранилище секретов",
		},
		Route: Route{Page: Network, Anchor: "proxy-status"},
	},
	{
		ID: "rate-updates", Label: "Automatic rate updates",
		Description: "Set how often rates are refreshed", Category: "Calculator",
		Keywords: []string{"currency", "exchange", "обновление курса", "валюта"},
		Route:    Route{Page: Calculator, Anchor: "rate-updates"},
	},
	{
		ID: "calculator-runtime", Label: "Calculator runtime",
		Description: "Check calculator availability and view runtime setup guidance", Category: "Calculator",
		Keywords: []string{"runtime", "availability", "доступность", "вычислитель"},
		Route:    Route{Page: Calculator, Anchor: "calculator-runtime"},
	},
	{
		ID: "refresh-rates", Label: "Update exchange rates",
		Description: "Download rates now without changing automatic updates", Category: "Calculator",
		Keywords: []string{"currency", "exchange", "обновить курс", "валюта"},
		Route:    Route{Page: Calculator, Anchor: "refresh-rates"},
	},
	{
		ID: "reset-search-ranking", Label: "Reset Search Ranking",
		Description: "Clear search ranking preferences while keeping Favorites, aliases and launch history",
		Category:    "General",
		Keywords: []string{
			"reset ranking", "clear search ranking", "search personalization", "search preferences",
			"clear personalization", "сбросить ранжирование", "очистить ранжирование",
			"персонализация поиска", "настройки поиска",
		},
		Route: Route{Page: General, Anchor: "reset-search-ranking"},
	},
	{
		ID: "translator-default-provider", Label: "Default translation provider", Category: "Translator",
		Description: "Choose the provider for new Translate sessions",
		Keywords:    []string{"translator", "переводчик", "провайдер", "перевод"},
		Route:       Route{Page: Translator, Anchor: "translator-default-provider"},
	},
	{
		ID: "translator-auto-translate", Label: "Auto Translate", Category: "Translator",
		Description: "Translate submitted text after a pause when Auto Translate is on",
		Keywords:    []string{"automatic translation", "автоперевод", "переводчик"},
		Route:       Route{Page: Translator, Anchor: "translator-auto-translate"},
	},
	{
		ID: "translator-languages", Label: "Translation language defaults", Category: "Translator",
		Description: "Configure source, primary and reverse languages together",
		Keywords:    []string{"language", "auto reverse", "языки перевода", "обратный перевод"},
		Route:       Route{Page: Translator, Anchor: "translator-languages"},
	},
	{
		ID: "translator-providers", Label: "Translation providers", Category: "Translator",
		Description: "Manage enabled providers and view admission, privacy and proxy routing",
		Keywords:    []string{"Yandex", "Google", "DeepL", "Bing", "direct", "proxy", "прокси", "провайдеры"},
		Route:       Route{Page: Translator, Anchor: "translator-providers"},
	},
	{
		ID: "translator-cloud", Label: "Cloud translation", Category: "Translator",
		Description: "Turn cloud translation on or off and stop pending requests",
		Keywords:    []string{"privacy", "облако", "конфиденциальность"},
		Route:       Route{Page: Translator, Anchor: "translator-cloud"},
	},
	{
		ID: "translator-integration", Label: "Translation desktop integration", Category: "Translator",
		Description: "Use manual Paste and Copy; selected text and paste-back are not available",
		Keywords:    []string{"selection", "clipboard", "вставка", "буфер", "выделенный текст"},
		Route:       Route{Page: Translator, Anchor: "translator-integration"},
	},
	{
		ID: "notes-retention", Label: "Keep deleted notes", Category: "Notes",
		Description: "Choose when deleted notes are permanently removed: 7, 30 or 90 days, or Never",
		Keywords: []string{
			"trash", "retention", "recently deleted", "restore", "корзина", "хранение", "удаленные заметки",
		},
		Route: Route{Page: Notes, Anchor: "notes-retention"},
	},
	{
		ID: "storage-maintenance", Label: "Storage maintenance", Category: "Storage",
		Description: "View DATA database and media use; clean unused media or compact the database",
		Keywords: []string{
			"data", "database", "sqlite", "wal", "media", "images", "unused media", "compact", "compaction",
			"automatic maintenance", "storage size", "free pages", "space", "хранилище", "данные",
			"база данных", "медиа", "изображения", "очистка", "сжатие", "свободное место",
		},
		Route: Route{Page: Storage, Anchor: "storage-maintenance"},
	},
	{
		ID: "storage-automatic", Label: "Automatic maintenance", Category: "Storage",
		Description: "Run bounded unused-media cleanup and incremental work while idle",
		Keywords:    []string{"automatic cleanup", "idle", "автоматическое обслуживание"},
		Route:       Route{Page: Storage, Anchor: "storage-automatic"},
	},
	{
		ID: "storage-unused-media", Label: "Clean unused media", Category: "Storage",
		Description: "Remove unused original images while retaining trash and Undo-held media",
		Keywords:    []string{"unused images", "garbage collection", "очистить медиа"},
		Route:       Route{Page: Storage, Anchor: "storage-unused-media"},
	},
	{
		ID: "storage-compact", Label: "Compact database", Category: "Storage",
		Description: "Confirm a DATA rebuild and view measured physical size reduction",
		Keywords:    []string{"vacuum", "compaction", "сжать базу"},
		Route:       Route{Page: Storage, Anchor: "storage-compact"},
	},
	{
		ID: "third-party-licenses", Label: "Third-party licenses", Category: "About",
		Description: "View local license texts and sources for third-party components",
		Keywords: []string{
			"licenses", "open source", "attributions", "copyright", "лицензии", "лицензия",
			"открытый код", "авторы", "авторские права", "благодарности",
		},
		Route: Route{Page: About, Object: "licenses"},
	},
	{
		ID: "theme-problems", Label: "Theme problems", Category: "Appearance",
		Description: "Show files that runix could not load from your theme folder",
		Keywords:    []string{"theme", "file", "invalid", "problem", "ошибка", "тема"},
		Route:       Route{Page: Appearance, Object: "problems"},
	},
}

// Search matches every query word across safe metadata, prioritizing visible labels.
// The launcher index is intentionally not rebuilt per snapshot; these fixed records
// use deterministic token matching without its fuzzy/usage ranking policy.
func Search(query string) []SearchResult {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return []SearchResult{}
	}
	words := strings.Fields(query)
	type rankedResult struct {
		result SearchResult
		rank   int
	}
	ranked := make([]rankedResult, 0, len(settings))
	for _, setting := range settings {
		label := strings.ToLower(setting.Label)
		allLabelWords, allLabelText, allMetadata := true, true, true
		for _, word := range words {
			labelWord, labelText := matchesWord(label, word), strings.Contains(label, word)
			allLabelWords = allLabelWords && labelWord
			allLabelText = allLabelText && labelText
			allMetadata = allMetadata && (labelWord || labelText || matchesMetadata(setting, word))
		}
		rank := -1
		switch {
		case label == query:
			rank = 0
		case allLabelWords:
			rank = 1
		case allLabelText:
			rank = 2
		case allMetadata:
			rank = 3
		}
		if rank >= 0 {
			candidate := rankedResult{result: SearchResult{
				ID: setting.ID, Label: setting.Label,
				Description: setting.Description, Path: setting.Category, Route: setting.Route,
			}, rank: rank}
			duplicate := false
			for i := range ranked {
				if ranked[i].result.Route == candidate.result.Route {
					duplicate = true
					if rank < ranked[i].rank {
						ranked[i] = candidate
					}
					break
				}
			}
			if !duplicate {
				ranked = append(ranked, candidate)
			}
		}
	}
	slices.SortStableFunc(ranked, func(a, b rankedResult) int { return a.rank - b.rank })
	results := make([]SearchResult, len(ranked))
	for i := range ranked {
		results[i] = ranked[i].result
	}
	return results
}

func matchesMetadata(setting Setting, word string) bool {
	return matchesWord(setting.Description, word) || matchesWord(setting.Category, word) ||
		matchesAny(setting.Keywords, word)
}

func matchesAny(values []string, word string) bool {
	for _, value := range values {
		if matchesWord(value, word) {
			return true
		}
	}
	return false
}

func matchesWord(value, query string) bool {
	for _, word := range strings.Fields(strings.ToLower(value)) {
		if strings.HasPrefix(word, query) {
			return true
		}
	}
	return false
}

var (
	ErrUnknownPage   = errors.New("unknown settings page")
	ErrUnknownTarget = errors.New("unknown settings target")
)

// Resolve validates settings routes and resolves setting anchors to their owning screen.
func Resolve(route Route) (Route, error) {
	known := false
	for _, p := range pages {
		if p.ID == route.Page {
			known = true
			break
		}
	}
	if !known {
		return Route{}, fmt.Errorf("%w: %q", ErrUnknownPage, route.Page)
	}
	validObject := route.Page == Appearance && (route.Object == "problems" || route.Object == "themes")
	if route.Page == About {
		id, detail := strings.CutPrefix(route.Object, "licenses/")
		validObject = route.Object == "licenses" || detail && licenses.Contains(id)
	}
	if route.Object != "" && !validObject {
		return Route{}, fmt.Errorf("%w: object %q", ErrUnknownTarget, route.Object)
	}
	if route.Page == About {
		id, detail := strings.CutPrefix(route.Object, "licenses/")
		validObject = route.Object == "licenses" || detail && licenses.Contains(id)
	}
	if route.Object != "" && !validObject {
		return Route{}, fmt.Errorf("%w: object %q", ErrUnknownTarget, route.Object)
	}
	if route.Anchor != "" {
		for _, setting := range settings {
			if setting.Route.Page == route.Page && setting.Route.Anchor == route.Anchor &&
				(route.Object == "" || route.Object == setting.Route.Object) {
				return setting.Route, nil
			}
		}
		return Route{}, fmt.Errorf("%w: anchor %q", ErrUnknownTarget, route.Anchor)
	}
	return route, nil
}

// ParseDestination resolves the page and optional anchor used by product navigation.
func ParseDestination(destination string) (Route, error) {
	page, anchor, _ := strings.Cut(destination, "#")
	return Resolve(Route{Page: Page(page), Anchor: anchor})
}

type Entry struct {
	Route Route `json:"route"`
	View  View  `json:"view"`
}
type View struct {
	Scroll  float64 `json:"scroll"`
	FocusID string  `json:"focusId,omitempty"`
}

// State stores the current route and bounded view state for each category and object.
type State struct {
	route Route
	views map[Route]View
}

func NewState(initial Route) (*State, error) {
	route, err := Resolve(initial)
	if err != nil {
		return nil, err
	}
	return &State{route: route, views: make(map[Route]View)}, nil
}

func (s *State) Current() Entry { return Entry{Route: s.route, View: s.views[viewKey(s.route)]} }

func (s *State) Navigate(route Route) (bool, error) {
	resolved, err := Resolve(route)
	if err != nil {
		return false, err
	}
	if s.route == resolved {
		return false, nil
	}
	s.route = resolved
	return true, nil
}

func viewKey(route Route) Route {
	if route.Object == "" {
		return Route{Page: route.Page}
	}
	return Route{Page: route.Page, Object: route.Object}
}

func (s *State) SaveView(view View)    { s.views[viewKey(s.route)] = view }
func (s *State) View(route Route) View { return s.views[viewKey(route)] }
