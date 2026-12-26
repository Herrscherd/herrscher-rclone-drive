package rclonedrive

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	contracts "github.com/Herrscherd/herrscher-contracts"
)

const (
	kindGoogleDrive    = "gdrive"
	kindDropbox        = "dropbox"
	kindOneDrive       = "onedrive"
	kindS3             = "s3"
	kindR2             = "r2"
	kindProton         = "proton"
	protonRcloneType   = "protondrive"
	settingAccessKey   = "access-key"
	settingRegion      = "region"
	settingEndpoint    = "endpoint"
	settingProvider    = "provider"
	settingAccount     = "account"
	settingUsername    = "username"
	settingSecret      = "secret"
	settingCode        = "code"
	settingPeerFolder  = "peer-folder"
	rcloneTypeSetting  = "type"
	rcloneSecretOption = "secret_access_key"
	providerCloudflare = "Cloudflare"
	providerAWS        = "AWS"
	regionAuto         = "auto"
)

var (
	// ErrNotKeyKind reports key settings asked for a kind that signs in otherwise.
	ErrNotKeyKind = errors.New("this kind is not reached with an access key")
	// ErrUnknownKind reports a kind the connector does not reach.
	ErrUnknownKind = errors.New("the drive connector reaches no such kind")
)

// BadSettingError reports a value the connector will not hand to rclone.
type BadSettingError struct {
	Setting string
}

func (e *BadSettingError) Error() string {
	return e.Setting + " is empty or holds a space or a control character"
}

func rcloneType(kind string) string {
	switch kind {
	case kindGoogleDrive:
		return "drive"
	case kindS3, kindR2:
		return kindS3
	case kindProton:
		return protonRcloneType
	}
	return kind
}

func keyKind(kind string) bool {
	return kind == kindS3 || kind == kindR2
}

func oauthParams(kind string) []string {
	if kind == kindGoogleDrive {
		return []string{"scope=drive"}
	}
	return nil
}

// R2Endpoint is the endpoint of the R2 storage of a Cloudflare account.
func R2Endpoint(account string) string {
	return "https://" + account + ".r2.cloudflarestorage.com"
}

func rcloneSettings(kind string, settings contracts.PluginConfig) (map[string]string, error) {
	if settings.Get(rcloneTypeSetting) != "" {
		rcloneOptions := maps.Clone(settings.Settings)
		delete(rcloneOptions, settingPeerFolder)
		return checkedSettings(rcloneOptions)
	}
	var derived map[string]string
	switch kind {
	case kindR2:
		derived = map[string]string{"provider": providerCloudflare, "region": regionAuto, "endpoint": R2Endpoint(settings.Get(settingAccount)), "no_check_bucket": "true"}
	case kindS3:
		provider := settings.Get(settingProvider)
		if provider == "" {
			provider = providerAWS
		}
		derived = map[string]string{"provider": provider}
		for _, key := range []string{settingRegion, settingEndpoint} {
			if value := settings.Get(key); value != "" {
				derived[key] = value
			}
		}
	default:
		return nil, ErrNotKeyKind
	}
	derived[rcloneTypeSetting] = kindS3
	derived["env_auth"] = "false"
	derived["access_key_id"] = settings.Get(settingAccessKey)
	return checkedSettings(derived)
}

func checkedSettings(settings map[string]string) (map[string]string, error) {
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		if !safeSettingValue(settings[key]) {
			return nil, &BadSettingError{Setting: key}
		}
	}
	return settings, nil
}

func keyEnvironment(name string, settings map[string]string, secret string) ([]string, error) {
	if !safeSettingValue(secret) {
		return nil, &BadSettingError{Setting: rcloneSecretOption}
	}
	prefix := remoteEnvPrefix + strings.ToUpper(name) + "_"
	env := make([]string, 0, len(settings)+1)
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		env = append(env, prefix+strings.ToUpper(key)+"="+settings[key])
	}
	return append(env, prefix+strings.ToUpper(rcloneSecretOption)+"="+secret), nil
}

func safeSettingValue(value string) bool {
	return value != "" && !strings.ContainsFunc(value, func(char rune) bool {
		return unicode.IsSpace(char) || unicode.IsControl(char)
	})
}
