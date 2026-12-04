package repo

import (
	"context"
	"errors"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2Types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/bporter816/aws-tui/internal/model"
)

type EC2 struct {
	ec2Client  *ec2.Client
	allowWrite bool
}

func NewEC2(ec2Client *ec2.Client, allowWrite bool) *EC2 {
	return &EC2{
		ec2Client:  ec2Client,
		allowWrite: allowWrite,
	}
}

func (e EC2) AllowWrite() bool {
	return e.allowWrite
}

func (e EC2) StartInstance(ctx context.Context, instanceId string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: []string{instanceId}})
	return err
}

// StopInstance stops an instance. force skips the guest OS shutdown (data in
// caches may be lost); hibernate saves memory to the root volume and only
// works on instances configured for hibernation.
func (e EC2) StopInstance(ctx context.Context, instanceId string, force, hibernate bool) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.StopInstances(ctx, &ec2.StopInstancesInput{
		InstanceIds: []string{instanceId},
		Force:       aws.Bool(force),
		Hibernate:   aws.Bool(hibernate),
	})
	return err
}

func (e EC2) RebootInstance(ctx context.Context, instanceId string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.RebootInstances(ctx, &ec2.RebootInstancesInput{InstanceIds: []string{instanceId}})
	return err
}

// TerminateInstance terminates an instance for good. AWS refuses it if
// termination protection is enabled.
func (e EC2) TerminateInstance(ctx context.Context, instanceId string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: []string{instanceId}})
	return err
}

func (e EC2) AttachVolume(ctx context.Context, volumeId, instanceId, device string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.AttachVolume(ctx, &ec2.AttachVolumeInput{
		VolumeId:   aws.String(volumeId),
		InstanceId: aws.String(instanceId),
		Device:     aws.String(device),
	})
	return err
}

// DetachVolume detaches a volume from an instance. force detaches it even if
// the instance doesn't release it, which can corrupt the file system.
func (e EC2) DetachVolume(ctx context.Context, volumeId, instanceId string, force bool) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.DetachVolume(ctx, &ec2.DetachVolumeInput{
		VolumeId:   aws.String(volumeId),
		InstanceId: aws.String(instanceId),
		Force:      aws.Bool(force),
	})
	return err
}

func (e EC2) DeleteVolume(ctx context.Context, volumeId string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.DeleteVolume(ctx, &ec2.DeleteVolumeInput{VolumeId: aws.String(volumeId)})
	return err
}

// CreateKeyPair creates a key pair and returns its private key. AWS keeps
// only the public key, so the private key can't be retrieved again.
func (e EC2) CreateKeyPair(ctx context.Context, name string, keyType ec2Types.KeyType, format ec2Types.KeyFormat) (string, error) {
	if !e.allowWrite {
		return "", ErrReadOnly
	}
	out, err := e.ec2Client.CreateKeyPair(ctx, &ec2.CreateKeyPairInput{
		KeyName:   aws.String(name),
		KeyType:   keyType,
		KeyFormat: format,
	})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.KeyMaterial), nil
}

// ImportKeyPair adds a key pair from a public key (OpenSSH, base64 DER or
// RFC 4716 format).
func (e EC2) ImportKeyPair(ctx context.Context, name string, publicKey []byte) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.ImportKeyPair(ctx, &ec2.ImportKeyPairInput{
		KeyName:           aws.String(name),
		PublicKeyMaterial: publicKey,
	})
	return err
}

// DeleteKeyPair deletes a key pair. Instances launched with it keep the
// public key in their authorized keys.
func (e EC2) DeleteKeyPair(ctx context.Context, keyPairId string) error {
	if !e.allowWrite {
		return ErrReadOnly
	}
	_, err := e.ec2Client.DeleteKeyPair(ctx, &ec2.DeleteKeyPairInput{KeyPairId: aws.String(keyPairId)})
	return err
}

func (e EC2) ListInstances(ctx context.Context) ([]model.EC2Instance, error) {
	pg := ec2.NewDescribeInstancesPaginator(
		e.ec2Client,
		&ec2.DescribeInstancesInput{},
	)
	var instances []model.EC2Instance
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2Instance{}, err
		}
		for _, v := range out.Reservations {
			for _, vv := range v.Instances {
				instances = append(instances, model.EC2Instance(vv))
			}
		}
	}
	return instances, nil
}

func (e EC2) ListKeyPairs(ctx context.Context) ([]model.EC2KeyPair, error) {
	out, err := e.ec2Client.DescribeKeyPairs(
		ctx,
		&ec2.DescribeKeyPairsInput{},
	)
	if err != nil {
		return []model.EC2KeyPair{}, err
	}
	var keyPairs []model.EC2KeyPair
	for _, v := range out.KeyPairs {
		keyPairs = append(keyPairs, model.EC2KeyPair(v))
	}
	return keyPairs, nil
}

func (e EC2) GetPublicKey(ctx context.Context, keyPairId string) (string, error) {
	out, err := e.ec2Client.DescribeKeyPairs(
		ctx,
		&ec2.DescribeKeyPairsInput{
			IncludePublicKey: aws.Bool(true),
			Filters: []ec2Types.Filter{
				{
					Name:   aws.String("key-pair-id"),
					Values: []string{keyPairId},
				},
			},
		},
	)
	if err != nil {
		return "", err
	}
	if len(out.KeyPairs) != 1 {
		return "", errors.New("should get exactly one key pair")
	}
	if out.KeyPairs[0].PublicKey == nil {
		return "", nil
	}
	return *out.KeyPairs[0].PublicKey, nil
}

func (e EC2) ListImages(ctx context.Context) ([]model.EC2Image, error) {
	pg := ec2.NewDescribeImagesPaginator(
		e.ec2Client,
		&ec2.DescribeImagesInput{
			Owners: []string{"self"},
		},
	)
	var images []model.EC2Image
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2Image{}, err
		}
		for _, v := range out.Images {
			images = append(images, model.EC2Image(v))
		}
	}
	return images, nil
}

func (e EC2) ListSecurityGroups(ctx context.Context) ([]model.EC2SecurityGroup, error) {
	pg := ec2.NewDescribeSecurityGroupsPaginator(
		e.ec2Client,
		&ec2.DescribeSecurityGroupsInput{},
	)
	var securityGroups []model.EC2SecurityGroup
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2SecurityGroup{}, err
		}
		for _, v := range out.SecurityGroups {
			securityGroups = append(securityGroups, model.EC2SecurityGroup(v))
		}
	}
	return securityGroups, nil
}

func (e EC2) ListSecurityGroupRules(ctx context.Context, securityGroupId string) ([]model.EC2SecurityGroupRule, error) {
	pg := ec2.NewDescribeSecurityGroupRulesPaginator(
		e.ec2Client,
		&ec2.DescribeSecurityGroupRulesInput{
			Filters: []ec2Types.Filter{
				{
					Name:   aws.String("group-id"),
					Values: []string{securityGroupId},
				},
			},
		},
	)
	var sgRules []model.EC2SecurityGroupRule
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2SecurityGroupRule{}, err
		}
		for _, v := range out.SecurityGroupRules {
			sgRules = append(sgRules, model.EC2SecurityGroupRule(v))
		}
	}
	return sgRules, nil
}

func (e EC2) ListVPCs(ctx context.Context) ([]model.EC2VPC, error) {
	pg := ec2.NewDescribeVpcsPaginator(
		e.ec2Client,
		&ec2.DescribeVpcsInput{},
	)
	var vpcs []model.EC2VPC
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2VPC{}, err
		}
		for _, v := range out.Vpcs {
			vpcs = append(vpcs, model.EC2VPC(v))
		}
	}
	return vpcs, nil
}

func (e EC2) ListSubnets(ctx context.Context, subnetIds []string) ([]model.EC2Subnet, error) {
	var pg *ec2.DescribeSubnetsPaginator
	if len(subnetIds) > 0 {
		pg = ec2.NewDescribeSubnetsPaginator(
			e.ec2Client,
			&ec2.DescribeSubnetsInput{
				SubnetIds: subnetIds,
			},
		)
	} else {
		pg = ec2.NewDescribeSubnetsPaginator(
			e.ec2Client,
			&ec2.DescribeSubnetsInput{},
		)
	}
	var subnets []model.EC2Subnet
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2Subnet{}, err
		}
		for _, v := range out.Subnets {
			subnets = append(subnets, model.EC2Subnet(v))
		}
	}
	return subnets, nil
}

func (e EC2) ListAvailabilityZones(ctx context.Context) ([]model.EC2AvailabilityZone, error) {
	out, err := e.ec2Client.DescribeAvailabilityZones(
		ctx,
		&ec2.DescribeAvailabilityZonesInput{},
	)
	if err != nil {
		return []model.EC2AvailabilityZone{}, err
	}
	var availabilityZones []model.EC2AvailabilityZone
	for _, v := range out.AvailabilityZones {
		availabilityZones = append(availabilityZones, model.EC2AvailabilityZone(v))
	}
	return availabilityZones, nil
}

func (e EC2) ListReservedInstances(ctx context.Context, filters []ec2Types.Filter) ([]model.EC2ReservedInstance, error) {
	out, err := e.ec2Client.DescribeReservedInstances(
		ctx,
		&ec2.DescribeReservedInstancesInput{
			Filters: filters,
		},
	)
	if err != nil {
		return []model.EC2ReservedInstance{}, err
	}
	var reservedInstances []model.EC2ReservedInstance
	for _, v := range out.ReservedInstances {
		reservedInstances = append(reservedInstances, model.EC2ReservedInstance(v))
	}
	return reservedInstances, nil
}

func (e EC2) ListInternetGateways(ctx context.Context) ([]model.EC2InternetGateway, error) {
	pg := ec2.NewDescribeInternetGatewaysPaginator(
		e.ec2Client,
		&ec2.DescribeInternetGatewaysInput{},
	)
	var internetGateways []model.EC2InternetGateway
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2InternetGateway{}, err
		}
		for _, v := range out.InternetGateways {
			internetGateways = append(internetGateways, model.EC2InternetGateway(v))
		}
	}
	return internetGateways, nil
}

func (e EC2) ListInternetGatewayAttachments(ctx context.Context, internetGatewayId string) ([]model.EC2InternetGatewayAttachment, error) {
	out, err := e.ec2Client.DescribeInternetGateways(
		ctx,
		&ec2.DescribeInternetGatewaysInput{
			InternetGatewayIds: []string{internetGatewayId},
		},
	)
	if err != nil {
		return []model.EC2InternetGatewayAttachment{}, err
	}
	if len(out.InternetGateways) != 1 {
		return []model.EC2InternetGatewayAttachment{}, errors.New("should get exactly 1 internet gateway")
	}
	var attachments []model.EC2InternetGatewayAttachment
	for _, v := range out.InternetGateways[0].Attachments {
		attachments = append(attachments, model.EC2InternetGatewayAttachment(v))
	}
	return attachments, nil
}

func (e EC2) ListVolumes(ctx context.Context, filters []ec2Types.Filter) ([]model.EC2Volume, error) {
	pg := ec2.NewDescribeVolumesPaginator(
		e.ec2Client,
		&ec2.DescribeVolumesInput{
			Filters: filters,
		},
	)
	var volumes []model.EC2Volume
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return []model.EC2Volume{}, err
		}
		for _, v := range out.Volumes {
			volumes = append(volumes, model.EC2Volume(v))
		}
	}
	return volumes, nil
}

func (e EC2) ListTags(ctx context.Context, resourceId string) (model.Tags, error) {
	pg := ec2.NewDescribeTagsPaginator(
		e.ec2Client,
		&ec2.DescribeTagsInput{
			Filters: []ec2Types.Filter{
				{
					Name:   aws.String("resource-id"),
					Values: []string{resourceId},
				},
			},
		},
	)
	var tags model.Tags
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return model.Tags{}, err
		}
		for _, v := range out.Tags {
			tags = append(tags, model.Tag{Key: *v.Key, Value: *v.Value})
		}
	}
	return tags, nil
}
