package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamTypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

// Calls that manage IAM users. Kept apart from iam.go to ease merging
// upstream.

func (i IAM) AllowWrite() bool {
	return i.allowWrite
}

// GetLoginProfile returns the user's console login profile, or nil if the
// user has no console access.
func (i IAM) GetLoginProfile(ctx context.Context, userName string) (*iamTypes.LoginProfile, error) {
	out, err := i.iamClient.GetLoginProfile(ctx, &iam.GetLoginProfileInput{UserName: aws.String(userName)})
	var notFound *iamTypes.NoSuchEntityException
	if errors.As(err, &notFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out.LoginProfile, nil
}

// SetPassword sets the user's console password. A user without a login
// profile gets one, which enables console access.
func (i IAM) SetPassword(ctx context.Context, userName, password string, resetRequired, hasLoginProfile bool) error {
	if !i.allowWrite {
		return ErrReadOnly
	}
	if hasLoginProfile {
		_, err := i.iamClient.UpdateLoginProfile(ctx, &iam.UpdateLoginProfileInput{
			UserName:              aws.String(userName),
			Password:              aws.String(password),
			PasswordResetRequired: aws.Bool(resetRequired),
		})
		return err
	}
	_, err := i.iamClient.CreateLoginProfile(ctx, &iam.CreateLoginProfileInput{
		UserName:              aws.String(userName),
		Password:              aws.String(password),
		PasswordResetRequired: resetRequired,
	})
	return err
}

// SetPasswordResetRequired makes the user choose a new password at the next
// console sign-in (or stops requiring it), keeping the current password.
func (i IAM) SetPasswordResetRequired(ctx context.Context, userName string, required bool) error {
	if !i.allowWrite {
		return ErrReadOnly
	}
	_, err := i.iamClient.UpdateLoginProfile(ctx, &iam.UpdateLoginProfileInput{
		UserName:              aws.String(userName),
		PasswordResetRequired: aws.Bool(required),
	})
	return err
}

// DisableConsoleAccess deletes the user's login profile (password). Access
// keys are not affected.
func (i IAM) DisableConsoleAccess(ctx context.Context, userName string) error {
	if !i.allowWrite {
		return ErrReadOnly
	}
	_, err := i.iamClient.DeleteLoginProfile(ctx, &iam.DeleteLoginProfileInput{UserName: aws.String(userName)})
	return err
}

// IAMUserDependencies is what has to be removed before IAM lets a user be
// deleted.
type IAMUserDependencies struct {
	UserName                   string
	LoginProfile               bool
	AccessKeys                 []string
	SigningCertificates        []string
	SSHPublicKeys              []string
	ServiceSpecificCredentials []string
	MFADevices                 []string // serial numbers
	InlinePolicies             []string
	AttachedPolicies           []string // ARNs
	Groups                     []string
}

// Describe lists the dependencies for a confirmation dialog, one per line.
func (d IAMUserDependencies) Describe() []string {
	var lines []string
	if d.LoginProfile {
		lines = append(lines, "console password")
	}
	add := func(kind string, items []string) {
		for _, item := range items {
			lines = append(lines, kind+" "+item)
		}
	}
	add("access key", d.AccessKeys)
	add("signing certificate", d.SigningCertificates)
	add("SSH public key", d.SSHPublicKeys)
	add("service-specific credential", d.ServiceSpecificCredentials)
	add("MFA device", d.MFADevices)
	add("inline policy", d.InlinePolicies)
	for _, arn := range d.AttachedPolicies {
		// policy names are unique in an account; the ARN is too long to show
		lines = append(lines, "attached policy "+arn[strings.LastIndex(arn, "/")+1:])
	}
	add("group membership", d.Groups)
	return lines
}

// GetUserDependencies finds everything DeleteUser has to remove first.
func (i IAM) GetUserDependencies(ctx context.Context, userName string) (IAMUserDependencies, error) {
	d := IAMUserDependencies{UserName: userName}
	user := aws.String(userName)

	profile, err := i.GetLoginProfile(ctx, userName)
	if err != nil {
		return d, err
	}
	d.LoginProfile = profile != nil

	keys := iam.NewListAccessKeysPaginator(i.iamClient, &iam.ListAccessKeysInput{UserName: user})
	for keys.HasMorePages() {
		out, err := keys.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.AccessKeyMetadata {
			d.AccessKeys = append(d.AccessKeys, aws.ToString(v.AccessKeyId))
		}
	}

	certs := iam.NewListSigningCertificatesPaginator(i.iamClient, &iam.ListSigningCertificatesInput{UserName: user})
	for certs.HasMorePages() {
		out, err := certs.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.Certificates {
			d.SigningCertificates = append(d.SigningCertificates, aws.ToString(v.CertificateId))
		}
	}

	sshKeys := iam.NewListSSHPublicKeysPaginator(i.iamClient, &iam.ListSSHPublicKeysInput{UserName: user})
	for sshKeys.HasMorePages() {
		out, err := sshKeys.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.SSHPublicKeys {
			d.SSHPublicKeys = append(d.SSHPublicKeys, aws.ToString(v.SSHPublicKeyId))
		}
	}

	creds, err := i.iamClient.ListServiceSpecificCredentials(ctx, &iam.ListServiceSpecificCredentialsInput{UserName: user})
	if err != nil {
		return d, err
	}
	for _, v := range creds.ServiceSpecificCredentials {
		d.ServiceSpecificCredentials = append(d.ServiceSpecificCredentials, aws.ToString(v.ServiceSpecificCredentialId))
	}

	mfa := iam.NewListMFADevicesPaginator(i.iamClient, &iam.ListMFADevicesInput{UserName: user})
	for mfa.HasMorePages() {
		out, err := mfa.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.MFADevices {
			d.MFADevices = append(d.MFADevices, aws.ToString(v.SerialNumber))
		}
	}

	inline := iam.NewListUserPoliciesPaginator(i.iamClient, &iam.ListUserPoliciesInput{UserName: user})
	for inline.HasMorePages() {
		out, err := inline.NextPage(ctx)
		if err != nil {
			return d, err
		}
		d.InlinePolicies = append(d.InlinePolicies, out.PolicyNames...)
	}

	attached := iam.NewListAttachedUserPoliciesPaginator(i.iamClient, &iam.ListAttachedUserPoliciesInput{UserName: user})
	for attached.HasMorePages() {
		out, err := attached.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.AttachedPolicies {
			d.AttachedPolicies = append(d.AttachedPolicies, aws.ToString(v.PolicyArn))
		}
	}

	groups := iam.NewListGroupsForUserPaginator(i.iamClient, &iam.ListGroupsForUserInput{UserName: user})
	for groups.HasMorePages() {
		out, err := groups.NextPage(ctx)
		if err != nil {
			return d, err
		}
		for _, v := range out.Groups {
			d.Groups = append(d.Groups, aws.ToString(v.GroupName))
		}
	}
	return d, nil
}

// isVirtualMFA reports whether serial is a virtual MFA device, which is
// deleted along with the user like the console does. Hardware tokens and
// passkeys are only deactivated.
func isVirtualMFA(serial string) bool {
	return strings.HasPrefix(serial, "arn:") && strings.Contains(serial, ":mfa/")
}

// DeleteUser removes the dependencies in d and then the user. Only what is
// listed in d is removed: if something was added since, IAM refuses to
// delete the user and the error says so. Steps that succeeded are not undone.
func (i IAM) DeleteUser(ctx context.Context, d IAMUserDependencies) error {
	if !i.allowWrite {
		return ErrReadOnly
	}
	user := aws.String(d.UserName)
	step := func(what string, err error) error {
		if err != nil {
			return fmt.Errorf("deleting user %v: %v: %w", d.UserName, what, err)
		}
		return nil
	}
	if d.LoginProfile {
		_, err := i.iamClient.DeleteLoginProfile(ctx, &iam.DeleteLoginProfileInput{UserName: user})
		if err := step("console password", err); err != nil {
			return err
		}
	}
	for _, id := range d.AccessKeys {
		_, err := i.iamClient.DeleteAccessKey(ctx, &iam.DeleteAccessKeyInput{UserName: user, AccessKeyId: aws.String(id)})
		if err := step("access key "+id, err); err != nil {
			return err
		}
	}
	for _, id := range d.SigningCertificates {
		_, err := i.iamClient.DeleteSigningCertificate(ctx, &iam.DeleteSigningCertificateInput{UserName: user, CertificateId: aws.String(id)})
		if err := step("signing certificate "+id, err); err != nil {
			return err
		}
	}
	for _, id := range d.SSHPublicKeys {
		_, err := i.iamClient.DeleteSSHPublicKey(ctx, &iam.DeleteSSHPublicKeyInput{UserName: user, SSHPublicKeyId: aws.String(id)})
		if err := step("SSH public key "+id, err); err != nil {
			return err
		}
	}
	for _, id := range d.ServiceSpecificCredentials {
		_, err := i.iamClient.DeleteServiceSpecificCredential(ctx, &iam.DeleteServiceSpecificCredentialInput{UserName: user, ServiceSpecificCredentialId: aws.String(id)})
		if err := step("service-specific credential "+id, err); err != nil {
			return err
		}
	}
	for _, serial := range d.MFADevices {
		_, err := i.iamClient.DeactivateMFADevice(ctx, &iam.DeactivateMFADeviceInput{UserName: user, SerialNumber: aws.String(serial)})
		if err := step("MFA device "+serial, err); err != nil {
			return err
		}
		if isVirtualMFA(serial) {
			_, err := i.iamClient.DeleteVirtualMFADevice(ctx, &iam.DeleteVirtualMFADeviceInput{SerialNumber: aws.String(serial)})
			if err := step("MFA device "+serial, err); err != nil {
				return err
			}
		}
	}
	for _, name := range d.InlinePolicies {
		_, err := i.iamClient.DeleteUserPolicy(ctx, &iam.DeleteUserPolicyInput{UserName: user, PolicyName: aws.String(name)})
		if err := step("inline policy "+name, err); err != nil {
			return err
		}
	}
	for _, arn := range d.AttachedPolicies {
		_, err := i.iamClient.DetachUserPolicy(ctx, &iam.DetachUserPolicyInput{UserName: user, PolicyArn: aws.String(arn)})
		if err := step("attached policy "+arn, err); err != nil {
			return err
		}
	}
	for _, group := range d.Groups {
		_, err := i.iamClient.RemoveUserFromGroup(ctx, &iam.RemoveUserFromGroupInput{UserName: user, GroupName: aws.String(group)})
		if err := step("group "+group, err); err != nil {
			return err
		}
	}
	_, err := i.iamClient.DeleteUser(ctx, &iam.DeleteUserInput{UserName: user})
	return step("user", err)
}
