package channel

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ChannelSnapshot is the minimal channel view required by the relay-gateway policy cache.
// It contains only the fields needed for routing and model selection; no credential field may enter inter-service responses.
type ChannelSnapshot struct {
	ChannelID    string   `json:"channel_id"`
	ProviderType string   `json:"provider_type"`
	BaseURL      string   `json:"base_url"`
	Enabled      bool     `json:"enabled"`
	Models       []string `json:"models"`
	SortOrder    int      `json:"sort_order"`
}

// InternalChannelSnapshot lets relay-gateway fetch the channel snapshot.
// It may only be mounted under the /internal group (where inter-service tokens are
// validated by usage.InternalAuth): previously the gateway issued an anonymous http.Get
// to /api/v1/channels, which required a user JWT, so it always got 401 and the control
// plane was effectively disconnected from the data plane.
func InternalChannelSnapshot(c *gin.Context) {
	channels, err := fetchAllChannels()
	if err != nil {
		// Do not echo database errors, to avoid leaking internal paths and schema details.
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load channel snapshot"})
		return
	}

	out := make([]ChannelSnapshot, 0, len(channels))
	for _, ch := range channels {
		models := make([]string, 0, len(ch.Models))
		for _, m := range ch.Models {
			models = append(models, m.ModelID)
		}
		out = append(out, ChannelSnapshot{
			ChannelID:    ch.ChannelID,
			ProviderType: ch.ProviderType,
			BaseURL:      ch.BaseURL,
			Enabled:      ch.Enabled,
			Models:       models,
			SortOrder:    ch.SortOrder,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}
