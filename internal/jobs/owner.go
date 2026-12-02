package jobs

import (
	"cv-extractor/internal/config"
	"cv-extractor/internal/models"
)

func ownerAllowed(owner *models.User, allowedUsername string) bool {
	allowed := config.NormalizeTelegramUsername(allowedUsername)
	if allowed == "" {
		return true
	}
	return owner != nil && config.NormalizeTelegramUsername(owner.TelegramUsername) == allowed
}
