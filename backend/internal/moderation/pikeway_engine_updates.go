package moderation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// pikeway_engine_updates.go applies partial profile edits using the existing
// credential, proxy and policy validation before one atomic settings write.

func (s *ContentModerationService) pikewayApplyConfigInput(ctx context.Context, cfg *ContentModerationConfig, input UpdateContentModerationConfigInput) error {
	if err := cfg.pikewayUpdateRiskExceptions(input); err != nil {
		return err
	}
	finish, err := cfg.pikewayPrepareEngineUpdate(input)
	if err != nil {
		return err
	}
	if err := validateContentModerationAPIKeyInputs(input.APIKeyEntries, input.APIKeyUpdates); err != nil {
		return err
	}
	if err := validateContentModerationAuditTextLimit(input.AuditUserTextMaxChars, "user text"); err != nil {
		return err
	}
	if err := validateContentModerationAuditTextLimit(input.AuditToolOutputMaxChars, "tool output"); err != nil {
		return err
	}
	if input.Enabled != nil {
		cfg.Enabled = *input.Enabled
	}
	if input.Mode != nil {
		cfg.Mode = strings.TrimSpace(*input.Mode)
	}
	if input.BaseURL != nil {
		cfg.BaseURL = strings.TrimSpace(*input.BaseURL)
	}
	if input.Model != nil {
		cfg.Model = strings.TrimSpace(*input.Model)
	}
	if input.ProxyID != nil {
		if *input.ProxyID > 0 {
			proxyID := *input.ProxyID
			cfg.ProxyID = &proxyID
		} else {
			cfg.ProxyID = nil
		}
	}
	if input.TimeoutMS != nil {
		cfg.TimeoutMS = *input.TimeoutMS
	}
	if input.SampleRate != nil {
		cfg.SampleRate = *input.SampleRate
	}
	if input.WorkerCount != nil {
		cfg.WorkerCount = *input.WorkerCount
	}
	if input.QueueSize != nil {
		cfg.QueueSize = *input.QueueSize
	}
	if input.BlockStatus != nil {
		cfg.BlockStatus = *input.BlockStatus
	}
	if input.BlockMessage != nil {
		cfg.BlockMessage = strings.TrimSpace(*input.BlockMessage)
	}
	if input.EmailOnHit != nil {
		cfg.EmailOnHit = *input.EmailOnHit
	}
	if input.AutoBanEnabled != nil {
		cfg.AutoBanEnabled = *input.AutoBanEnabled
	}
	if input.BanThreshold != nil {
		cfg.BanThreshold = *input.BanThreshold
	}
	if input.ViolationWindowHours != nil {
		cfg.ViolationWindowHours = *input.ViolationWindowHours
	}
	if input.RetryCount != nil {
		cfg.RetryCount = *input.RetryCount
	}
	if input.HitRetentionDays != nil {
		cfg.HitRetentionDays = *input.HitRetentionDays
	}
	if input.NonHitRetentionDays != nil {
		cfg.NonHitRetentionDays = *input.NonHitRetentionDays
	}
	if input.PreHashCheckEnabled != nil {
		cfg.PreHashCheckEnabled = *input.PreHashCheckEnabled
	}
	if input.CyberWarningEnabled != nil {
		cfg.CyberWarningEnabled = *input.CyberWarningEnabled
	}
	if input.CyberAutoBanEnabled != nil {
		cfg.CyberAutoBanEnabled = *input.CyberAutoBanEnabled
	}
	if input.CyberBanThreshold != nil {
		cfg.CyberBanThreshold = *input.CyberBanThreshold
	}
	if input.CyberWindowHours != nil {
		cfg.CyberWindowHours = *input.CyberWindowHours
	}
	if input.BlockedKeywords != nil {
		cfg.BlockedKeywords = normalizeBlockedKeywords(*input.BlockedKeywords)
	}
	if input.KeywordBlockingMode != nil {
		cfg.KeywordBlockingMode = strings.TrimSpace(*input.KeywordBlockingMode)
	}
	if input.ModelFilter != nil {
		cfg.ModelFilter = *input.ModelFilter
	}
	if input.AuditUserTextMaxChars != nil {
		cfg.AuditUserTextMaxChars = *input.AuditUserTextMaxChars
	}
	if input.AuditImages != nil {
		cfg.AuditImages = *input.AuditImages
	}
	if input.AuditToolOutputs != nil {
		cfg.AuditToolOutputs = *input.AuditToolOutputs
	}
	if input.AuditToolOutputMaxChars != nil {
		cfg.AuditToolOutputMaxChars = *input.AuditToolOutputMaxChars
	}
	if input.AllGroups != nil {
		cfg.AllGroups = *input.AllGroups
	}
	if input.GroupIDs != nil {
		cfg.GroupIDs = normalizeInt64IDs(*input.GroupIDs)
	}
	if input.RecordNonHits != nil {
		cfg.RecordNonHits = *input.RecordNonHits
	}
	if input.Thresholds != nil {
		cfg.Thresholds = mergeContentModerationThresholds(ContentModerationDefaultThresholds(), *input.Thresholds)
	}
	// Clear or replacement removes prior metadata with the old pool. Append
	// retains existing order; later metadata alignment discards attributes for
	// removed keys so they cannot attach by an obsolete list position.
	if input.ClearAPIKey {
		cfg.APIKey = ""
		cfg.APIKeys = []string{}
		cfg.APIKeyMetadata = []ContentModerationAPIKeyMetadata{}
	} else {
		apiKeysMode := normalizeContentModerationAPIKeysMode(input.APIKeysMode)
		if input.DeleteAPIKeyHashes != nil && apiKeysMode != contentModerationAPIKeysModeReplace {
			cfg.APIKeys = deleteModerationAPIKeysByHash(cfg.apiKeys(), *input.DeleteAPIKeyHashes)
			cfg.APIKey = ""
		}
		entries := normalizeContentModerationAPIKeyEntryInputs(input.APIKeyEntries)
		newKeys := make([]string, 0, len(entries))
		if input.APIKeys != nil {
			newKeys = append(newKeys, *input.APIKeys...)
		}
		for _, entry := range entries {
			newKeys = append(newKeys, entry.APIKey)
		}
		if input.APIKeys != nil || input.APIKeyEntries != nil {
			if apiKeysMode == contentModerationAPIKeysModeReplace {
				cfg.APIKeys = normalizeModerationAPIKeys(newKeys)
				cfg.APIKeyMetadata = []ContentModerationAPIKeyMetadata{}
			} else {
				cfg.APIKeys = normalizeModerationAPIKeys(append(cfg.apiKeys(), newKeys...))
			}
			cfg.APIKey = ""
		}
		if input.APIKey != nil && strings.TrimSpace(*input.APIKey) != "" {
			cfg.APIKeys = normalizeModerationAPIKeys(append(cfg.APIKeys, *input.APIKey))
			cfg.APIKey = ""
		}
		if input.APIKeyUpdates != nil {
			if err := applyContentModerationAPIKeyMetadataUpdates(cfg, *input.APIKeyUpdates); err != nil {
				return err
			}
		}
		// Supplied entry attributes override saved key metadata so an
		// existing key can receive a new
		// weight or note.
		applyContentModerationAPIKeyEntryMetadata(cfg, entries)
	}
	if err := s.validateConfig(ctx, cfg); err != nil {
		return err
	}
	cfg.normalize()

	finish()
	return nil
}

func (s *ContentModerationService) pikewayUpdateConfig(ctx context.Context, input UpdateContentModerationConfigInput) (*ContentModerationConfigView, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.pikewayApplyConfigInput(ctx, cfg, input); err != nil {
		return nil, err
	}
	for _, engine := range []string{PikewayModerationOpenAI, PikewayModerationTypeSafe} {
		edit, ok := input.EngineConfigs[engine]
		if !ok {
			continue
		}
		// Nested edits only permit engine-owned fields; shared policy belongs to the
		// top-level input, and nested engine maps cannot recurse.
		profileEdit := UpdateContentModerationConfigInput{
			PikewayEngineInput: PikewayEngineInput{Engine: &engine},
			BaseURL:            edit.BaseURL, Model: edit.Model, ProxyID: edit.ProxyID,
			APIKey: edit.APIKey, APIKeys: edit.APIKeys, APIKeyEntries: edit.APIKeyEntries,
			APIKeyUpdates: edit.APIKeyUpdates, APIKeysMode: edit.APIKeysMode,
			DeleteAPIKeyHashes: edit.DeleteAPIKeyHashes, ClearAPIKey: edit.ClearAPIKey,
			TimeoutMS: edit.TimeoutMS, RetryCount: edit.RetryCount, Thresholds: edit.Thresholds,
		}
		selected := cfg.Engine
		if err := s.pikewayApplyConfigInput(ctx, cfg, profileEdit); err != nil {
			return nil, err
		}
		cfg.Engine = selected
	}
	for engine := range input.EngineConfigs {
		if !pikewayValidEngine(engine) || engine == "" {
			return nil, fmt.Errorf("invalid moderation engine profile")
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal content moderation config: %w", err)
	}
	if err := s.settingRepo.Set(ctx, SettingKeyContentModerationConfig, string(raw)); err != nil {
		return nil, fmt.Errorf("save content moderation config: %w", err)
	}
	s.replaceRuntimeConfig(cfg, raw)
	s.InvalidateProxyCache()
	return s.pikewayConfigView(cfg), nil
}
