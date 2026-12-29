package main

import (
	"cmp"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	eksv1beta1 "dev.upbound.io/models/io/upbound/m/aws/eks/v1beta1"
	iamv1beta1 "dev.upbound.io/models/io/upbound/m/aws/iam/v1beta1"
)

const (
	lbControllerNamespace      = "kube-system"
	lbControllerServiceAccount = "aws-load-balancer-controller"
)

// loadBalancerController is the AWS Load Balancer Controller. It creates the
// network load balancers of k8gb's CoreDNS and of Envoy Gateway. Kubernetes' own
// integration would create a classic load balancer, which can't serve UDP.
//
// It gets its AWS permissions through EKS Pod Identity, so it needs no OIDC
// provider, no annotation on its service account and no restart. The agent for
// that is part of the EKS.
type loadBalancerController struct{ noValidate }

func (loadBalancerController) Build(in *input) (built, error) {
	if !in.needsLoadBalancers() {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyLBControllerRole:   iamRole(in, keyLBControllerRole, podIdentityTrustPolicy),
		keyLBControllerPolicy: iamPolicy(in, keyLBControllerPolicy, oneLine(lbControllerPolicyFile)),
		keyLBControllerAttachment: rolePolicyAttachment(in, &iamv1beta1.RolePolicyAttachmentSpecForProvider{
			RoleRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderRoleRef{Name: ptr.To(in.objectName(keyLBControllerRole))},
			// By name: a selector could find the policy of the backups.
			PolicyArnRef: &iamv1beta1.RolePolicyAttachmentSpecForProviderPolicyArnRef{Name: ptr.To(in.objectName(keyLBControllerPolicy))},
		}),
		keyLBControllerPodIdentity: lbControllerPodIdentity(in),
		keyLBControllerRelease:     lbControllerRelease(in),
	}
	messages := gate(in, models, in.clusterName != "" && in.accountID != "" && in.vpcID != "",
		"eks-cluster reports its ARN and network its VPC", keyLBControllerPodIdentity, keyLBControllerRelease)
	resources, err := toComposedResources(in, models)

	edges := []usageEdge{clusterOutlives("usage-lbcontroller-eks", keyLBControllerRelease,
		"AWS Load Balancer Controller Release must finish uninstalling before the EKS cluster is deleted")}
	// Without its permissions the controller can't delete its last load balancer,
	// and that would stay in the VPC with the finalizer of its Service.
	for _, needed := range []resource.Name{
		keyLBControllerPodIdentity, keyLBControllerAttachment, keyLBControllerRole, keyLBControllerPolicy,
	} {
		edges = append(edges, usageEdge{
			Key: "usage-" + needed + "-release", Of: needed, By: keyLBControllerRelease,
			Reason: "AWS Load Balancer Controller needs its " + identities[needed].kind + " until it has deleted its load balancers",
		})
	}
	return built{resources: resources, messages: messages, edges: edges}, err
}

func lbControllerPodIdentity(in *input) *eksv1beta1.PodIdentityAssociation {
	observed := func(field string) string {
		return in.observedString(keyLBControllerPodIdentity, "spec.forProvider."+field)
	}
	return &eksv1beta1.PodIdentityAssociation{
		Spec: &eksv1beta1.PodIdentityAssociationSpec{
			ProviderConfigRef: awsProviderConfig[eksv1beta1.PodIdentityAssociationSpecProviderConfigRef](in),
			ForProvider: &eksv1beta1.PodIdentityAssociationSpecForProvider{
				Region:         ptr.To(in.region),
				ClusterName:    known(cmp.Or(in.clusterName, observed("clusterName"))),
				Namespace:      ptr.To(lbControllerNamespace),
				ServiceAccount: ptr.To(lbControllerServiceAccount),
				RoleArn:        known(cmp.Or(in.roleARN(keyLBControllerRole), observed("roleArn"))),
				Tags:           identityTags(in, keyLBControllerPodIdentity),
			},
		},
	}
}

func lbControllerRelease(in *input) *helmv1beta1.Release {
	const values = "spec.forProvider.values."
	// The chart is installed at once, but the controller runs only when it can
	// assume its role: Helm would wait for pods that can't start. Once it runs it
	// isn't stopped: nothing else can delete the load balancers.
	replicas := 0
	if in.ready[keyLBControllerPodIdentity] || in.scaledUp(keyLBControllerRelease, values+"replicaCount") {
		replicas = 2
	}
	chartValues := map[string]any{
		"region": in.region,
		// Our Services have the annotations that this webhook would set. It
		// would block the creation of every Service in the cluster while the
		// controller is down.
		"enableServiceMutatorWebhook": false,
		"serviceAccount":              map[string]any{"name": lbControllerServiceAccount},
		"replicaCount":                replicas,
	}
	setKnown(chartValues, "clusterName", cmp.Or(in.clusterName, in.observedString(keyLBControllerRelease, values+"clusterName")))
	// The controller needs the VPC's id from us. Looking it up from a pod fails
	// under the hop limit of the instance metadata service, and it would crash in
	// a loop.
	setKnown(chartValues, "vpcId", cmp.Or(in.vpcID, in.observedString(keyLBControllerRelease, values+"vpcId")))
	return release(in, readyOnceDeployed(in, keyLBControllerRelease), &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("aws-load-balancer-controller", "https://aws.github.io/eks-charts", lbControllerVersion),
		Namespace:           ptr.To(lbControllerNamespace),
		SkipCreateNamespace: ptr.To(true),
		Wait:                ptr.To(true),
		Values:              &chartValues,
	})
}

// networkLoadBalancerAnnotations make a Service an internet-facing network load
// balancer of the controller. "external" means the controller: "nlb" would be
// Kubernetes' own integration, which can't serve UDP and TCP on one port.
//
// Targets exist only in zones with a node. Without cross-zone balancing the
// address of a zone that has none would answer nothing.
func networkLoadBalancerAnnotations() map[string]any {
	return map[string]any{
		"service.beta.kubernetes.io/aws-load-balancer-type":            "external",
		"service.beta.kubernetes.io/aws-load-balancer-nlb-target-type": "instance",
		"service.beta.kubernetes.io/aws-load-balancer-scheme":          "internet-facing",
		"service.beta.kubernetes.io/aws-load-balancer-attributes":      "load_balancing.cross_zone.enabled=true",
	}
}
