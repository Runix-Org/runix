package desktop

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

func (s *ExecSuite) TestURLFieldCodesAndInstalledWrappers() {
	rawURL := "https://example.invalid/a?x=$(never);y=%i&z='two words'"
	for _, test := range []struct {
		command string
		want    []string
	}{
		{"app %u", []string{"app", rawURL}},
		{"app --url=%u", []string{"app", "--url=" + rawURL}},
		{
			`wrapper run --file-forwarding browser @@u %U @@`,
			[]string{"wrapper", "run", "--file-forwarding", "browser", "@@u", rawURL, "@@"},
		},
	} {
		s.Run(test.command, func() {
			argv, err := CompileURLExec(Entry{Exec: ExecValue{Decoded: test.command}}, rawURL)
			s.Require().NoError(err)
			s.Equal(test.want, argv)
		})
	}
	for _, command := range []string{
		"app", "app %f", "app %F", "app %u %U", "app %u%u", `app "%u"`,
		"app embedded%U", "app %i", "app %%u", "app %Z %u",
	} {
		s.Run(command, func() {
			_, err := CompileURLExec(Entry{Exec: ExecValue{Decoded: command}}, rawURL)
			s.Error(err)
		})
	}
}

func (s *DBusLaunchSuite) TestOpenUsesFreedesktopSignatureWithoutActivateOrExecRetry() {
	address := s.privateBus()
	var opens, activates atomic.Int32
	rawURL := "https://example.invalid/a?query=%u&value=two%20words"
	conn := s.service(address, "org.runix.URL", func(map[string]dbus.Variant) *dbus.Error {
		activates.Add(1)
		return nil
	})
	type openCall struct {
		uris    []string
		data    map[string]dbus.Variant
		message dbus.Message
	}
	calls := make(chan openCall, 2)
	s.Require().NoError(conn.ExportMethodTable(map[string]interface{}{
		"Activate": func(map[string]dbus.Variant) *dbus.Error { activates.Add(1); return nil },
		"Open": func(message dbus.Message, uris []string, data map[string]dbus.Variant) *dbus.Error {
			opens.Add(1)
			calls <- openCall{uris: uris, data: data, message: message}
			if len(uris) == 1 && strings.Contains(uris[0], "refuse") {
				return dbus.NewError("org.runix.Refused", []interface{}{"URL refused"})
			}
			return nil
		},
	}, "/org/runix/URL", "org.freedesktop.Application"))
	entry, environment, report, _ := s.fixture()
	entry.Source.ID = "org.runix.URL.desktop"
	entry.DBusActivatable = true
	entry.Exec.Decoded = "app forbidden %u"
	launcher := NewLauncher(append(environment, "DBUS_SESSION_BUS_ADDRESS="+address))
	defer launcher.Close()
	s.Require().NoError(launcher.OpenURL(context.Background(), entry, rawURL))
	first := <-calls
	s.Equal([]string{rawURL}, first.uris)
	s.Empty(first.data)
	s.Equal(dbus.SignatureOf([]string{}, map[string]dbus.Variant{}), first.message.Headers[dbus.FieldSignature].Value())
	s.Equal("Open", first.message.Headers[dbus.FieldMember].Value())
	s.ErrorContains(launcher.OpenURL(context.Background(), entry, "https://example.invalid/refuse"), "URL refused")
	<-calls
	s.Equal(int32(2), opens.Load())
	s.Zero(activates.Load())
	s.NoFileExists(report)
}

func (s *DBusLaunchSuite) TestOpenTimeoutDoesNotRetryAndPrivateUsesExplicitExec() {
	address := s.privateBus()
	var calls atomic.Int32
	conn := s.service(address, "org.runix.SlowURL", func(map[string]dbus.Variant) *dbus.Error {
		return nil
	})
	started := make(chan struct{}, 1)
	releaseCall := make(chan struct{})
	defer close(releaseCall)
	s.Require().NoError(conn.ExportMethodTable(map[string]interface{}{
		"Open": func([]string, map[string]dbus.Variant) *dbus.Error {
			calls.Add(1)
			started <- struct{}{}
			<-releaseCall
			return nil
		},
	}, "/org/runix/SlowURL", "org.freedesktop.Application"))
	entry, environment, reportPath, release := s.fixture()
	entry.Source.ID = "org.runix.SlowURL.desktop"
	entry.DBusActivatable = true
	entry.Exec.Decoded = "app forbidden %u"
	launcher := NewLauncher(append(environment, "DBUS_SESSION_BUS_ADDRESS="+address))
	defer launcher.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- launcher.OpenURL(ctx, entry, "https://example.invalid/slow") }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		s.FailNow("Open did not reach the private bus")
	}
	cancel()
	s.Require().Error(<-result)
	s.Equal(int32(1), calls.Load())
	s.NoFileExists(reportPath)
	rawURL := "https://example.invalid/private"
	s.Require().NoError(launcher.OpenPrivateURL(context.Background(), entry,
		ExecValue{Decoded: "app installed-wrapper --private %u"}, rawURL))
	report := s.capture(reportPath)
	s.Equal([]string{"installed-wrapper", "--private", rawURL}, report.Args)
	s.Equal(int32(1), calls.Load())
	s.finish(report, release)
}
