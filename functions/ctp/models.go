package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
)

const (
	externalNameAnnotation = "crossplane.io/external-name"
	readyAnnotation        = "crossplane.io/ready"

	ctpIDTag       = "upbound.io/ctp-id"
	ctpResourceTag = "upbound.io/ctp-resource"
)

// annotated is metadata with these annotations. toComposedResources adds the
// name and the namespace.
func annotated(annotations map[string]string) *metav1.ObjectMeta {
	if len(annotations) == 0 {
		return nil
	}
	return &metav1.ObjectMeta{Annotations: &annotations}
}

// readyOnceDeployed marks a Release ready once its chart is deployed.
// provider-helm can leave Ready at Unavailable after that, and
// function-auto-ready would wait for it for ever. The annotation passes over that
// without misrepresenting the state of the Release.
func readyOnceDeployed(in *input, key resource.Name) map[string]string {
	if !in.deployed[key] {
		return map[string]string{}
	}
	return map[string]string{readyAnnotation: "True"}
}

// release is a Helm release in the control plane's cluster.
func release(in *input, annotations map[string]string, forProvider *helmv1beta1.ReleaseSpecForProvider) *helmv1beta1.Release {
	return &helmv1beta1.Release{
		Metadata: annotated(annotations),
		Spec: &helmv1beta1.ReleaseSpec{
			ForProvider:       forProvider,
			ProviderConfigRef: inClusterProviderConfig[helmv1beta1.ReleaseSpecProviderConfigRef](in),
		},
	}
}

func chart(name, repository, version string) *helmv1beta1.ReleaseSpecForProviderChart {
	return &helmv1beta1.ReleaseSpecForProviderChart{Name: &name, Repository: &repository, Version: &version}
}

// object is a Kubernetes object in the control plane's cluster.
func object(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return &kubernetesv1alpha1.Object{
		Spec: &kubernetesv1alpha1.ObjectSpec{
			ForProvider:       &kubernetesv1alpha1.ObjectSpecForProvider{Manifest: &manifest},
			ProviderConfigRef: inClusterProviderConfig[kubernetesv1alpha1.ObjectSpecProviderConfigRef](in),
		},
	}
}

// watched is an object that another controller owns. Its Object has policies of
// its own instead of those of the managementMode.
func watched(in *input, policies []string, manifest map[string]any) *kubernetesv1alpha1.Object {
	o := object(in, manifest)
	o.Spec.ManagementPolicies = policyItems[kubernetesv1alpha1.ObjectSpecManagementPoliciesItem](policies)
	return o
}

// patched is an object that a Helm release installed, of which the manifest has
// only what is added. Its Object never deletes it, in any mode.
func patched(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return watched(in, in.policiesWithoutDelete(), manifest)
}

// loadBalancerGate are the management policies of an Object that watches a
// Service of type LoadBalancer. It never changes the Service, but its deletion
// waits until the Service is gone. That is when the AWS Load Balancer Controller
// has removed the load balancer, its target groups and its security groups,
// because the controller holds a finalizer on the Service.
func loadBalancerGate(p *parameters) []string {
	if p.managementMode == modeProvision || p.managementMode == modeObserveOnly {
		return []string{"Observe"}
	}
	return []string{"Observe", "Delete"}
}

// A configRef is the providerConfigRef of a model.
type configRef interface {
	~struct {
		Kind *string `json:"kind,omitempty"`
		Name *string `json:"name,omitempty"`
	}
}

// inClusterProviderConfig is the Helm or Kubernetes ProviderConfig of the
// control plane's cluster. The EKS makes both, named after the id.
func inClusterProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.id)}
}

func awsProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.providerConfigName)}
}

// policyItems converts management policies to a model's enum type.
func policyItems[T ~string](policies []string) *[]T {
	out := make([]T, len(policies))
	for i, p := range policies {
		out[i] = T(p)
	}
	return &out
}

// known is nil for an empty string, and setKnown leaves its key out. A value that
// comes from a status, and that no observed resource has either, is never written
// as an empty one.
func known(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func setKnown(object map[string]any, key, value string) {
	if value != "" {
		object[key] = value
	}
}

// identityTags find a resource in AWS without prior state: AWS assigns most
// identifiers itself, so an untagged resource can't be imported. A
// RolePolicyAttachment takes no tags; it is imported by a derived name.
func identityTags(in *input, key resource.Name) *map[string]string {
	return &map[string]string{ctpIDTag: in.id, ctpResourceTag: string(key)}
}
