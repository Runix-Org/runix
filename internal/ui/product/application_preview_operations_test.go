package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/desktop"
	"runix/internal/launchable"
	"runix/internal/notifications"
)

type applicationPreviewOperationsSuite struct{ suite.Suite }

func TestApplicationPreviewOperationsSuite(t *testing.T) {
	suite.Run(t, new(applicationPreviewOperationsSuite))
}

func (s *applicationPreviewOperationsSuite) adapter() (*applicationPreviewAdapter, chan func()) {
	s.T().Helper()
	root := s.T().TempDir()
	path := filepath.Join(root, "captured.desktop")
	s.Require().NoError(os.WriteFile(path, []byte(
		"[Desktop Entry]\nType=Application\nName=Captured\nExec=/bin/true\n"), 0o600))
	provider := desktop.NewProvider(desktop.CatalogConfig{Roots: []string{root}}, nil)
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	s.T().Cleanup(registry.Close)
	s.Require().NoError(registry.Start(s.T().Context(), nil))
	id := (launchable.Identity{ProviderID: "desktop", ItemID: "captured.desktop"}).String()
	s.Require().Eventually(func() bool {
		_, _, ok := registry.Catalog().Lookup(id)
		return ok
	}, 2*time.Second, time.Millisecond)
	_, target, ok := registry.Catalog().Lookup(id)
	s.Require().True(ok)
	posts := make(chan func(), 8)
	publisher := notifications.New()
	s.T().Cleanup(publisher.Close)
	a := &applicationPreviewAdapter{
		catalog: registry.Catalog, provider: provider, sequence: 3,
		preview: &applicationPreview{Title: "Captured", CopyAll: "captured original metadata"}, publisher: publisher,
		operations: applicationPreviewOperations{
			target: target, path: path, post: func(fn func()) { posts <- fn },
			launches: &launchAdapter{screenInstance: 7, visible: true, interactionRevision: 11},
		},
	}
	s.T().Cleanup(a.stop)
	return a, posts
}

func (s *applicationPreviewOperationsSuite) deliver(posts <-chan func()) {
	s.T().Helper()
	select {
	case fn := <-posts:
		fn()
	case <-time.After(time.Second):
		s.FailNow("operation did not deliver a completion")
	}
}

func (s *applicationPreviewOperationsSuite) TestLaunchUsesCapturedTargetAndNoQueryLearning() {
	a, posts := s.adapter()
	launches := a.operations.launches
	captured := make(chan launchable.Target, 1)
	release := make(chan struct{})
	accounted := make(chan launchable.Activation, 2)
	hidden := false
	launches.controller = launchable.NewLaunchController(func(ctx context.Context, target launchable.Target) (
		launchable.ExecutionResult, error,
	) {
		captured <- target
		select {
		case <-release:
			return launchable.ExecutionResult{}, nil
		case <-ctx.Done():
			return launchable.ExecutionResult{}, ctx.Err()
		}
	}, func(fn func()) { posts <- fn }, func(outcome launchable.LaunchOutcome) {
		launches.value.Busy = outcome.State.Busy
		hidden = outcome.Hide && launches.externalCurrent()
	})
	s.T().Cleanup(launches.stop)
	launches.controller.SetSuccessHandler(func(value launchable.Activation) { accounted <- value })
	launches.controller.VisibilityChanged(true)
	launches.controller.Select("a different live search selection")
	command := applicationPreviewCommand{Action: "launch", Generation: 3, Instance: 7}
	s.True(a.command(command))
	s.Equal(a.operations.target, <-captured)
	s.False(a.command(command), "pending submission must not enqueue another launch")
	close(release)
	s.deliver(posts)
	s.True(hidden)
	s.Equal(launchable.Activation{Target: a.operations.target}, <-accounted)
	select {
	case value := <-accounted:
		s.Fail("duplicate usage accounting", "%+v", value)
	default:
	}
	s.True(launches.controller.BeforeShow())
	s.False(launches.controller.BeforeShow())
}

func (s *applicationPreviewOperationsSuite) TestStaleSourceAndInstanceKeepMetadataReadable() {
	a, _ := s.adapter()
	command := applicationPreviewCommand{Action: "reveal", Generation: 3, Instance: 8}
	calls := 0
	a.operations.reveal = func(context.Context, string) error { calls++; return nil }
	s.False(a.command(command))
	command.Instance = 7

	command.Generation = 2
	s.False(a.command(command))
	command.Generation = 3
	a.operations.target.Generation++
	s.False(a.command(command))
	s.Zero(calls)
	text, ok := a.copyValue("all")
	s.True(ok)
	s.Equal("captured original metadata", text)
	s.Contains(a.publisher.Snapshot()[0].SessionDetails, "reopen Preview")
}

func (s *applicationPreviewOperationsSuite) TestLateLaunchCountsOnceWithoutHidingReplacementScreen() {
	a, posts := s.adapter()
	launches := a.operations.launches
	release := make(chan struct{})
	accounted := make(chan launchable.Activation, 2)
	hidden := false
	launches.controller = launchable.NewLaunchController(func(ctx context.Context, _ launchable.Target) (
		launchable.ExecutionResult, error,
	) {
		select {
		case <-release:
			return launchable.ExecutionResult{}, nil
		case <-ctx.Done():
			return launchable.ExecutionResult{}, ctx.Err()
		}
	}, func(fn func()) { posts <- fn }, func(outcome launchable.LaunchOutcome) {
		launches.value.Busy = outcome.State.Busy
		hidden = outcome.Hide && launches.externalCurrent()
	})
	s.T().Cleanup(launches.stop)
	launches.controller.SetSuccessHandler(func(value launchable.Activation) { accounted <- value })
	launches.controller.VisibilityChanged(true)
	s.True(a.command(applicationPreviewCommand{Action: "launch", Generation: 3, Instance: 7}))
	launches.screenInstance++
	launches.interactionRevision++
	close(release)
	s.deliver(posts)
	s.False(hidden, "a successful old handoff must not hide a replacement screen")
	s.Equal(launchable.Activation{Target: a.operations.target}, <-accounted)
}

func (s *applicationPreviewOperationsSuite) TestRevealFailureRetainsPageAndAllowsExplicitRetry() {
	a, posts := s.adapter()
	calls := make(chan string, 2)
	release := make(chan struct{})
	a.operations.reveal = func(ctx context.Context, path string) error {
		calls <- path
		select {
		case <-release:
			return errors.New("FileManager1 service unavailable")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	command := applicationPreviewCommand{Action: "reveal", Generation: 3, Instance: 7}
	s.True(a.command(command))
	s.Equal(a.operations.path, <-calls)
	s.False(a.command(command))
	close(release)
	s.deliver(posts)
	s.False(a.operations.busy)
	s.Equal("Captured", a.preview.Title)
	s.Equal("Could not show desktop file", a.publisher.Snapshot()[0].Title)
	s.True(a.command(command))
	s.Equal(a.operations.path, <-calls)
	s.deliver(posts)
}

func (s *applicationPreviewOperationsSuite) TestLateRevealAndLaunchCannotAffectReplacementInteraction() {
	for _, change := range []string{"screen", "visibility", "snapshot"} {
		s.Run(change, func() {
			a, posts := s.adapter()
			release := make(chan struct{})
			a.operations.reveal = func(ctx context.Context, _ string) error {
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			s.True(a.command(applicationPreviewCommand{Action: "reveal", Generation: 3, Instance: 7}))
			sequence, revision := a.sequence, a.operations.launches.interactionRevision
			a.operations.launches.externalGuard = func() bool { return a.operationCurrent(sequence, revision) }
			s.True(a.operations.launches.externalCurrent())
			switch change {
			case "screen":
				a.operations.launches.screenInstance++
				a.operations.launches.interactionRevision++
			case "visibility":
				a.operations.launches.visible = false
				a.operations.launches.interactionRevision++
			case "snapshot":
				a.sequence++
			}
			close(release)
			s.deliver(posts)
			s.False(a.operations.launches.externalCurrent())
			s.Empty(a.publisher.Snapshot(), "old completion must not publish feedback into a replacement")
			s.False(a.operations.busy)
		})
	}
}

func (s *applicationPreviewOperationsSuite) TestShutdownCancelsAndJoinsReveal() {
	a, posts := s.adapter()
	started, stopped := make(chan struct{}), make(chan struct{})
	a.operations.reveal = func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	s.True(a.command(applicationPreviewCommand{Action: "reveal", Generation: 3, Instance: 7}))
	<-started
	a.stop()
	<-stopped
	s.deliver(posts)
	s.Empty(a.publisher.Snapshot())
	s.Nil(a.preview)
}
