package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

// network is the VPC with its subnets.
type network struct{ noValidate }

func (network) Build(in *input) (built, error) {
	var subnets []awsv1alpha1.NetworkSpecParametersSubnetsItem
	if err := convertViaJSON(&subnets, in.subnets); err != nil {
		return built{}, errors.Wrap(err, "cannot convert subnets")
	}
	parameters := &awsv1alpha1.NetworkSpecParameters{
		ID:                 ptr.To(in.id),
		Region:             ptr.To(in.region),
		ProviderConfigName: ptr.To(in.providerConfigName),
		ManagementPolicies: policyItems[awsv1alpha1.NetworkSpecParametersManagementPoliciesItem](in.managementPolicies()),
		VpcCidrBlock:       ptr.To(in.vpcCidrBlock),
		Subnets:            &subnets,
	}
	if names := in.networkExternalNames(); len(names) > 0 {
		parameters.ExternalNames = &names
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyNetwork: &awsv1alpha1.Network{Spec: &awsv1alpha1.NetworkSpec{Parameters: parameters}},
	})
	return built{resources: resources}, err
}
