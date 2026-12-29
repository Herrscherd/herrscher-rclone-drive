// Package rclonedrive is the drive connector of herrscher: the kinds gdrive,
// dropbox, onedrive, proton, s3 and r2, reached through rclone, and the
// operations ls, read and write on them. herrscher gives them their verbs,
// their self tools, the access of each agent, the approvals, the journal and
// the local files; this package owns rclone alone, its configuration in the
// directory herrscher keeps for the family, the locks on it and the secrets
// it hands rclone through the environment of each run.
package rclonedrive

import (
	"context"
	"errors"

	contracts "github.com/Herrscherd/herrscher-contracts"
	"github.com/Herrscherd/herrscher-contracts/connector"
)

const (
	// Family is the first word of the connector's verbs.
	Family = "drive"
	// ListEntries is the most entries a listing returns.
	ListEntries = 1000
	// CopyBytes is the largest file a read streams or a write sends.
	CopyBytes      = 64 << 20
	listDataBytes  = 8 << 20
	paramDrive     = "drive"
	paramPath      = "path"
	paramTo        = "to"
	paramFrom      = "from"
	operationLs    = "ls"
	operationRead  = "read"
	operationWrite = "write"
)

// Connector declares the drive connector.
func Connector() *connector.Connector {
	return connector.New(Family, kinds(), build,
		connector.NewOperation(connector.OperationSpec{
			Name: operationLs, Help: "rclonedrive.op.ls", Resource: contracts.ResourceFolder, Effect: contracts.EffectRead,
			Params:       []connector.OperationParam{driveParam(), pathParam(false)},
			MaxDataBytes: listDataBytes,
		}, list).WithText(listText),
		connector.NewOperation(connector.OperationSpec{
			Name: operationRead, Help: "rclonedrive.op.read", Resource: contracts.ResourceFolder, Effect: contracts.EffectRead,
			Params: []connector.OperationParam{
				driveParam(), pathParam(true),
				{Name: paramTo, Help: "rclonedrive.param.to", Role: connector.ParamLocalSink},
			},
			Stream: true, MaxBytes: CopyBytes,
		}, read),
		connector.NewOperation(connector.OperationSpec{
			Name: operationWrite, Help: "rclonedrive.op.write", Resource: contracts.ResourceFolder, Effect: contracts.EffectWrite,
			Params: []connector.OperationParam{
				driveParam(), pathParam(true),
				{Name: paramFrom, Help: "rclonedrive.param.from", Role: connector.ParamLocalSource, Required: true},
			},
			MaxBytes: CopyBytes,
		}, write),
	).WithHooks(connector.Hooks{Holds: holds, Forget: forget, Tool: tool, Peer: peer})
}

func driveParam() connector.OperationParam {
	return connector.OperationParam{Name: paramDrive, Help: "rclonedrive.param.drive", Role: connector.ParamTarget, Required: true}
}

func pathParam(required bool) connector.OperationParam {
	return connector.OperationParam{Name: paramPath, Help: "rclonedrive.param.path", Role: connector.ParamScopedPath, Required: required}
}

func peerFolderSetting() connector.Setting {
	return connector.Setting{Key: settingPeerFolder, Help: "rclonedrive.setting.peer_folder"}
}

func kinds() []connector.Kind {
	secret := connector.Setting{Key: settingSecret, Help: "rclonedrive.setting.secret", Required: true, Secret: true}
	accessKey := connector.Setting{Key: settingAccessKey, Help: "rclonedrive.setting.access_key", Required: true}
	return []connector.Kind{
		browserKind(kindGoogleDrive),
		browserKind(kindDropbox),
		browserKind(kindOneDrive),
		{
			Name: kindProton, Help: "rclonedrive.kind.proton", SignIn: connector.SignInInteractive,
			Settings: []connector.Setting{
				{Key: settingUsername, Help: "rclonedrive.setting.username", Required: true},
				{Key: settingSecret, Help: "rclonedrive.setting.password", Required: true, Secret: true, SignInOnly: true},
				{Key: settingCode, Help: "rclonedrive.setting.code", Secret: true, SignInOnly: true},
				peerFolderSetting(),
			},
			Interactive: protonSignIn,
		},
		{
			Name: kindS3, Help: "rclonedrive.kind.s3", SignIn: connector.SignInKeys,
			Settings: []connector.Setting{
				accessKey,
				{Key: settingRegion, Help: "rclonedrive.setting.region"},
				{Key: settingEndpoint, Help: "rclonedrive.setting.endpoint"},
				{Key: settingProvider, Help: "rclonedrive.setting.provider"},
				secret,
				peerFolderSetting(),
			},
		},
		{
			Name: kindR2, Help: "rclonedrive.kind.r2", SignIn: connector.SignInKeys,
			Settings: []connector.Setting{
				{Key: settingAccount, Help: "rclonedrive.setting.account", Required: true},
				accessKey,
				secret,
				peerFolderSetting(),
			},
		},
	}
}

func browserKind(kind string) connector.Kind {
	return connector.Kind{
		Name: kind, Help: "rclonedrive.kind." + kind, SignIn: connector.SignInInteractive,
		Settings: []connector.Setting{peerFolderSetting()}, Interactive: browserSignIn(kind), Linked: true,
	}
}

type remote struct {
	name   string
	runner Rclone
}

func (r *remote) location(path connector.ScopedPath) string {
	return r.name + ":" + path.String()
}

func build(ctx context.Context, config connector.Config, secrets connector.Secrets) (*remote, error) {
	if err := checkPeerFolder(config); err != nil {
		return nil, err
	}
	runner := NewRclone(config.Dir)
	name := config.Instance.String()
	if !keyKind(config.Kind) {
		return &remote{name: name, runner: runner}, nil
	}
	settings, err := rcloneSettings(config.Kind, config.Settings)
	if err != nil {
		return nil, err
	}
	secret, err := secrets.Secret(ctx, settingSecret)
	if err != nil {
		return nil, err
	}
	env, err := keyEnvironment(name, settings, secret.Reveal())
	if err != nil {
		return nil, err
	}
	return &remote{name: name, runner: runner.With(env).WithoutConfig()}, nil
}

func list(ctx context.Context, drive *remote, call connector.OperationCall) (connector.OperationOutput, error) {
	items, truncated, err := drive.runner.List(ctx, drive.location(call.Path(paramPath)), ListEntries)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	if items == nil {
		items = []Item{}
	}
	return connector.OperationOutput{Data: items, Meta: listing{Truncated: truncated}}, nil
}

func read(ctx context.Context, drive *remote, call connector.OperationCall) (connector.OperationOutput, error) {
	target := drive.location(call.Path(paramPath))
	item, err := drive.runner.Stat(ctx, target)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	if item.IsDir {
		return connector.OperationOutput{}, ErrIsFolder
	}
	stream, err := drive.runner.Cat(ctx, target, call.MaxBytes)
	if err != nil {
		return connector.OperationOutput{}, err
	}
	return connector.OperationOutput{Stream: stream}, nil
}

func write(ctx context.Context, drive *remote, call connector.OperationCall) (connector.OperationOutput, error) {
	source, given := call.Source(paramFrom)
	if !given {
		return connector.OperationOutput{}, &unsentError{cause: connector.ErrMissingParam}
	}
	size, sized := call.SourceSize(paramFrom)
	started, err := drive.runner.Write(ctx, drive.location(call.Path(paramPath)), source, size, sized)
	if err != nil && !started {
		return connector.OperationOutput{}, &unsentError{cause: err}
	}
	return connector.OperationOutput{}, err
}

type unsentError struct {
	cause error
}

func (e *unsentError) Error() string { return e.cause.Error() }

func (e *unsentError) Unwrap() []error { return []error{e.cause, connector.ErrUnsent} }

func holds(_ context.Context, dir string, instance contracts.ConnectorName) (bool, error) {
	return NewRclone(dir).HasRemote(instance.String())
}

func forget(ctx context.Context, config connector.Config) error {
	if keyKind(config.Kind) {
		return nil
	}
	return NewRclone(config.Dir).DeleteRemote(ctx, config.Instance.String())
}

func tool(ctx context.Context, dir string) (connector.Tool, error) {
	runner := NewRclone(dir)
	found := connector.Tool{Command: runner.Command(), Remedy: "rclonedrive.health.remedy"}
	version, err := runner.Version(ctx)
	found.Version = version
	return found, err
}

func browserSignIn(kind string) connector.InteractiveSignIn {
	return func(ctx context.Context, run connector.SignInRun) (connector.Grant, error) {
		runner := NewRclone(run.Config.Dir)
		name := run.Config.Instance.String()
		var err error
		if run.Linked() {
			note := linkNote(run)
			err = runner.SignIn(ctx, name, kind, run.Claim, func(link string) { run.Link(link, note) })
		} else {
			err = announce(run, kind)
			if err == nil {
				err = runner.CreateRemote(ctx, name, rcloneType(kind), oauthParams(kind), run.Terminal, run.Claim)
			}
		}
		if err != nil {
			return connector.Grant{}, err
		}
		return grantedWithoutSecrets(runner.privateConfig(ctx, name))
	}
}

func grantedWithoutSecrets(err error) (connector.Grant, error) {
	if err != nil {
		return connector.Grant{}, err
	}
	return connector.Grant{Secrets: make(map[string]connector.Secret)}, nil
}

func linkNote(run connector.SignInRun) string {
	if run.Text == nil {
		return ""
	}
	return run.Text("rclonedrive.sign_in_link_note", nil)
}

func announce(run connector.SignInRun, kind string) error {
	if run.Terminal.Out == nil || run.Text == nil {
		return nil
	}
	_, err := run.Terminal.Out.Write([]byte(run.Text("rclonedrive.sign_in_starting", map[string]any{"Kind": kind}) + "\n"))
	return err
}

// ErrNoPassword reports a Proton sign in run without the password.
var ErrNoPassword = errors.New("a proton drive needs the password of the account")

func protonSignIn(ctx context.Context, run connector.SignInRun) (connector.Grant, error) {
	password, given := run.Secrets[settingSecret]
	if !given || !password.Valid() {
		return connector.Grant{}, ErrNoPassword
	}
	login := ProtonLogin{Username: run.Config.Settings.Get(settingUsername), Password: password.Reveal()}
	if code, coded := run.Secrets[settingCode]; coded {
		login.Code = code.Reveal()
	}
	runner := NewRclone(run.Config.Dir)
	name := run.Config.Instance.String()
	if err := runner.CreateProtonRemote(ctx, name, login, run.Claim); err != nil {
		return connector.Grant{}, err
	}
	return grantedWithoutSecrets(runner.privateConfig(ctx, name))
}
