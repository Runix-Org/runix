package translationprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"runix/internal/datadb"
	"runix/internal/networksettings"
	"runix/internal/preferences"
	"runix/internal/secretstorage"
)

type corpusCase struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Text     string `json:"text"`
	Category string `json:"category"`
}

type liveStats struct {
	latencies []time.Duration
	successes int
}

func TestLiveAdmission(t *testing.T) {
	provider := os.Getenv("RUNIX_TRANSLATION_LIVE")
	if provider == "" {
		t.Skip("set RUNIX_TRANSLATION_LIVE=google|yandex|deepl|microsoft to opt in")
	}
	if provider != "google" && provider != "yandex" && provider != "deepl" && provider != "microsoft" {
		t.Fatalf("unsupported live provider %q", provider)
	}
	corpusBytes, err := os.ReadFile(filepath.Join("testdata", "corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus []corpusCase
	if err = json.Unmarshal(corpusBytes, &corpus); err != nil || len(corpus) < 51 {
		t.Fatal("invalid translation corpus")
	}
	full := os.Getenv("RUNIX_TRANSLATION_CORPUS") == "1"
	cases := corpus
	if !full {
		cases = []corpusCase{corpus[0], corpus[20], corpus[40], corpus[41]}
	}

	var clientBase *http.Client
	if provider == "google" || provider == "yandex" {
		clientBase = networksettings.NewDirectClient()
		defer clientBase.CloseIdleConnections()
	} else {
		data, dataErr := datadb.Open(t.Context(), datadb.Environment{DataHome: t.TempDir()})
		if dataErr != nil {
			t.Fatal(dataErr)
		}
		defer func() {
			if closeErr := data.Close(context.Background()); closeErr != nil {
				t.Error(closeErr)
			}
		}()
		store := preferences.NewDatabase(data)
		secrets, managerErr := secretstorage.New(store)
		if managerErr != nil {
			t.Fatal("create isolated secret storage")
		}
		defer secrets.Close()
		manager, managerErr := networksettings.New(store, secrets)
		if managerErr != nil {
			t.Fatal("create isolated network settings")
		}
		defer manager.Close()
		clientBase = manager.Client()
	}
	probe, err := New(provider, clientBase.Transport)
	if err != nil {
		t.Fatal("create provider probe")
	}

	mainStats, edgeStats := liveStats{}, liveStats{}
	for i, c := range cases {
		if i > 0 {
			time.Sleep(time.Second)
		}
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		item, translateErr := probe.Translate(ctx, c.Source, c.Target, c.Text)
		cancel()
		elapsed := time.Since(started)
		stats := &mainStats
		if full && i >= 40 {
			stats = &edgeStats
		}
		stats.latencies = append(stats.latencies, elapsed)
		if translateErr != nil {
			var statusErr *StatusError
			if errors.As(translateErr, &statusErr) {
				fmt.Fprintf(t.Output(), "case=%s translated= status=HTTP_%d latency=%s error=%s\n",
					c.ID, statusErr.StatusCode, elapsed, safeError(translateErr))
				if statusErr.StatusCode == http.StatusUnauthorized || statusErr.StatusCode == http.StatusForbidden ||
					statusErr.StatusCode == http.StatusTooManyRequests {
					break
				}
			} else {
				fmt.Fprintf(t.Output(), "case=%s translated= status=failed latency=%s error=%s\n",
					c.ID, elapsed, safeError(translateErr))
				if errors.Is(translateErr, context.Canceled) || errors.Is(translateErr, context.DeadlineExceeded) ||
					errors.Is(translateErr, errNetworkFailure) {
					break
				}
			}
			if !full {
				break
			}
			continue
		}
		stats.successes++
		fmt.Fprintf(t.Output(), "case=%s translated=%q detectedSource=%q status=success latency=%s\n",
			c.ID, item.Text, item.DetectedSource, elapsed)
	}
	mainLabel := "main40"
	if !full {
		mainLabel = "smoke"
	}
	printSummary(t, mainLabel, mainStats)
	if full {
		printSummary(t, "edge11", edgeStats)
	}
	successes := mainStats.successes + edgeStats.successes
	if successes == 0 || (!full && successes != len(cases)) {
		t.Fatal("live provider did not pass the selected admission checks")
	}
}

func printSummary(t *testing.T, label string, stats liveStats) {
	if len(stats.latencies) == 0 {
		return
	}
	sort.Slice(stats.latencies, func(i, j int) bool { return stats.latencies[i] < stats.latencies[j] })
	fmt.Fprintf(t.Output(), "summary set=%s n=%d success=%d median=%s p95=%s\n",
		label, len(stats.latencies), stats.successes,
		percentile(stats.latencies, .5), percentile(stats.latencies, .95))
}

func percentile(values []time.Duration, p float64) time.Duration {
	if len(values) == 0 {
		return 0
	}
	idx := int(float64(len(values)-1)*p + .5)
	return values[idx]
}
