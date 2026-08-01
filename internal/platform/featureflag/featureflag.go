// Package featureflag wraps the ConfigCat SDK behind a minimal interface.
// With no SDK key configured (local dev, CI) it degrades to a client that
// always returns the caller-supplied default — no network calls, no panics.
package featureflag

import (
	"context"

	configcat "github.com/configcat/go-sdk/v9"
)

type Client interface {
	BoolValue(ctx context.Context, key, userID string, defaultValue bool) bool
	Close()
}

type configCatClient struct {
	client *configcat.Client
}

type noopClient struct{}

func New(sdkKey string) Client {
	if sdkKey == "" {
		return noopClient{}
	}
	client := configcat.NewClient(sdkKey)
	return &configCatClient{client: client}
}

func (c *configCatClient) BoolValue(ctx context.Context, key, userID string, defaultValue bool) bool {
	var user *configcat.UserData
	if userID != "" {
		user = &configcat.UserData{Identifier: userID}
	}
	return c.client.GetBoolValue(key, defaultValue, user)
}

func (c *configCatClient) Close() { c.client.Close() }

func (noopClient) BoolValue(_ context.Context, _, _ string, defaultValue bool) bool {
	return defaultValue
}

func (noopClient) Close() {}
