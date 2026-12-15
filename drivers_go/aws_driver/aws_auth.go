package awsdriver

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Reopen only an already configured SSO profile, once per failed read. Normal
// role, credential-process and session refresh remains the AWS CLI's job.
func withAWSLogin(config awsConfig, args []string, read func() ([]byte, error)) ([]byte, error) {
	out, err := read()
	switch {
	case err == nil:
		return out, nil
	default:
	}
	if !canRenewAWSLogin(config, args, err) {
		return nil, err
	}
	return renewAWSLogin(config, args, read, err)
}

func canRenewAWSLogin(config awsConfig, args []string, err error) bool {
	message := strings.ToLower(err.Error())
	profile, _, valid := validateAWSTail(args)
	expired := strings.Contains(message, "expired") || strings.Contains(message, "unauthorizedssotoken") || strings.Contains(message, "error loading sso token")
	if !valid || !validProfile(profile) || !expired {
		return false
	}
	if strings.Contains(message, "sso") {
		return true
	}
	configured, configErr := runAWSCommand(config, profileSettingArgs(profile, "sso_session"), "checking configured SSO session", true)
	return configErr == nil && strings.TrimSpace(string(configured)) != ""
}

func renewAWSLogin(config awsConfig, args []string, read func() ([]byte, error), err error) ([]byte, error) {
	profile, _, _ := validateAWSTail(args)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, config.executable, "sso", "login", "--profile", profile, "--no-cli-pager")
	stdout, stderr := awsBoundedBuffer{limit: config.maxOutputBytes}, awsBoundedBuffer{limit: config.maxOutputBytes}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	switch loginErr := cmd.Run(); {
	case loginErr != nil || stdout.exceeded() || stderr.exceeded():
		return nil, fmt.Errorf("cannot renew AWS SSO profile %q after %v: login=%v; complete any provider sign-in prompt and retry; output: %s %s", profile, err, loginErr, stdout.data.String(), stderr.data.String())
	default:
		return read()
	}
}
