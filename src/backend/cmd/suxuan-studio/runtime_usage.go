package main

import (
	"log/slog"
	"os"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/quota"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func (s *runtimeServices) buildUsage(store *servicesqlite.UsageRepository, logger *slog.Logger) error {
	observer, err := quota.NewFileObserver(os.Getenv("SUXUAN_STUDIO_QUOTA_FILE"))
	if err != nil {
		return err
	}
	s.poller, err = application.NewQuotaPoller(store, observer, logger)
	if err != nil {
		return err
	}
	normalizers, err := usage.NewNormalizerRegistry(map[string]usage.Normalizer{
		"claude": usage.AnthropicNormalizer{}, "codex": usage.OpenAINormalizer{}, "deepseek-harness": usage.DeepSeekNormalizer{}, "antigravity": usage.AntigravityNormalizer{},
	})
	if err != nil {
		return err
	}
	s.usage, err = application.NewUsageService(store, store, s.poller, normalizers, s.registry)
	return err
}
