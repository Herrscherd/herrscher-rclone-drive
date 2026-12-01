package rclonedrive

import (
	"context"
	"errors"
	"slices"
	"testing"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connectortest"
)

type keptSecrets map[string]string

func (k keptSecrets) Secret(_ context.Context, key string) (contracts.ConnectorSecret, error) {
	value, held := k[key]
	if !held {
		return contracts.ConnectorSecret{}, contracts.ErrConnectorSecretMissing
	}
	return contracts.NewConnectorSecret(value)
}

func (k keptSecrets) Replace(_ context.Context, key string, secret contracts.ConnectorSecret) error {
	k[key] = secret.Reveal()
	return nil
}

func mustName(t *testing.T, raw string) contracts.ConnectorName {
	t.Helper()
	name, err := contracts.ParseConnectorName(raw)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestTheConnectorPassesItsDeclarationCheck(t *testing.T) {
	connectortest.CheckConnectorDeclarations(t, Connector())
	if err := contracts.ValidateFamily(Connector().Family(), []string{"session", "agent"}, nil); err != nil {
		t.Fatalf("ValidateFamily = %v", err)
	}
}

func TestANewAndAnEarlierKeyDriveReachRcloneWithTheSameSettings(t *testing.T) {
	ctx := context.Background()
	fresh, err := build(ctx, contracts.ConnectorConfig{Instance: mustName(t, "assets"), Kind: kindR2, Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: map[string]string{
		settingAccount: "acct", settingAccessKey: "AKID",
	}}}, keptSecrets{settingSecret: "s3cr/t+key="})
	if err != nil {
		t.Fatal(err)
	}
	earlier, err := build(ctx, contracts.ConnectorConfig{Instance: mustName(t, "assets"), Kind: kindR2, Dir: t.TempDir(), Settings: contracts.PluginConfig{Settings: map[string]string{
		"type": "s3", "env_auth": "false", "provider": "Cloudflare", "region": "auto", "endpoint": "https://acct.r2.cloudflarestorage.com", "no_check_bucket": "true", "access_key_id": "AKID",
	}}}, keptSecrets{settingSecret: "s3cr/t+key="})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fresh.runner.env, earlier.runner.env) || !fresh.runner.unlocked {
		t.Fatalf("environments differ:\nnew     %q\nearlier %q", fresh.runner.env, earlier.runner.env)
	}
	for _, want := range []string{"RCLONE_CONFIG_ASSETS_ENDPOINT=https://acct.r2.cloudflarestorage.com", "RCLONE_CONFIG_ASSETS_ACCESS_KEY_ID=AKID", "RCLONE_CONFIG_ASSETS_SECRET_ACCESS_KEY=s3cr/t+key="} {
		if !slices.Contains(fresh.runner.env, want) {
			t.Errorf("environment %q lacks %q", fresh.runner.env, want)
		}
	}
}

func TestAKeyDriveRefusesAValueRcloneWouldMisread(t *testing.T) {
	ctx := context.Background()
	for _, secret := range []string{"has space", "trailing "} {
		_, err := build(ctx, contracts.ConnectorConfig{Instance: mustName(t, "s3"), Kind: kindS3, Settings: contracts.PluginConfig{Settings: map[string]string{settingAccessKey: "AKID"}}}, keptSecrets{settingSecret: secret})
		if _, bad := errors.AsType[*BadSettingError](err); !bad {
			t.Errorf("secret %q: err = %v, want a BadSettingError", secret, err)
		}
	}
	_, err := build(ctx, contracts.ConnectorConfig{Instance: mustName(t, "s3"), Kind: kindS3, Settings: contracts.PluginConfig{Settings: map[string]string{settingAccessKey: "AK ID"}}}, keptSecrets{settingSecret: "s"})
	if _, bad := errors.AsType[*BadSettingError](err); !bad {
		t.Fatalf("an access key with a space: err = %v, want a BadSettingError", err)
	}
}
