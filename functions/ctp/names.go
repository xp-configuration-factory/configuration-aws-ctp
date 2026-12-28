package main

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"
)

// The composition resource names. Renaming one deletes the live resource and
// creates another. They are also the value of the tag upbound.io/ctp-resource,
// by which the import Composition finds a resource again.
const (
	keyNetwork resource.Name = "network"
	keyCluster resource.Name = "eks-cluster"

	keyUXPRelease         resource.Name = "uxp-release"
	keyCertManagerRelease resource.Name = "certmanager-release"

	keyEnvoyGatewayRelease resource.Name = "envoy-gateway-release"
	keyEnvoyProxy          resource.Name = "envoy-proxy-config"
	keyGatewayClass        resource.Name = "gateway-class"

	keyLBControllerRole        resource.Name = "lb-controller-role"
	keyLBControllerPolicy      resource.Name = "lb-controller-policy"
	keyLBControllerAttachment  resource.Name = "lb-controller-attach"
	keyLBControllerPodIdentity resource.Name = "lb-controller-pia"
	keyLBControllerRelease     resource.Name = "lb-controller-release"

	keyK8gbRelease resource.Name = "k8gb-release"
	keyK8gbCoreDNS resource.Name = "k8gb-coredns-observe"
	keyK8gbZone    resource.Name = "k8gb-zone-delegation-observe"
	keyK8gbNudge   resource.Name = "k8gb-bootstrap-nudge"

	keyArgoCDRelease        resource.Name = "argocd-release"
	keyArgoCDGateway        resource.Name = "argocd-gateway"
	keyArgoCDRoute          resource.Name = "argocd-httproute"
	keyArgoCDGatewayService resource.Name = "argocd-gateway-service"
	keyArgoCDIssuer         resource.Name = "argocd-issuer"
	keyArgoCDCertificate    resource.Name = "argocd-cert"
	keyArgoCDApplication    resource.Name = "argocd-app"

	keyBackupBucket      resource.Name = "backup-bucket"
	keyBackupConfig      resource.Name = "backup-config"
	keyBackupRBAC        resource.Name = "backup-rbac"
	keyBackupRBACBinding resource.Name = "backup-rbac-binding"
	keyBackupSchedule    resource.Name = "backup-schedule"

	keyOIDCProvider           resource.Name = "oidc-provider"
	keyBackupRole             resource.Name = "backup-irsa-role"
	keyBackupPolicy           resource.Name = "backup-s3-policy"
	keyBackupPolicyAttachment resource.Name = "backup-policy-attachment"
	keyBackupServiceAccount   resource.Name = "backup-sa"
	keyControllerRestart      resource.Name = "controller-restart"

	keyBackupSourceConfig resource.Name = "backup-source-config"
	keyBackupRestore      resource.Name = "backup-restore"

	keyLicenseSecret resource.Name = "uxp-license-secret"
	keyLicense       resource.Name = "uxp-license"

	keyVPARelease           resource.Name = "vpa-release"
	keyMetricsServerRelease resource.Name = "metrics-server-release"

	keyKnativeOperatorRelease  resource.Name = "knative-operator-release"
	keyKnativeServingNamespace resource.Name = "knative-serving-ns"
	keyKnativeServing          resource.Name = "knative-serving-cr"

	keyRuntimeConfig resource.Name = "upbound-runtime-config"
)

// keyK8gbEIP is the i-th Elastic IP of k8gb's CoreDNS, one per public subnet.
func keyK8gbEIP(i int) resource.Name {
	return resource.Name("k8gb-eip-" + strconv.Itoa(i))
}

var k8gbEIPKey = regexp.MustCompile(`^k8gb-eip-\d+$`)

const (
	platformAPI   = "aws.platform.upbound.io/v1alpha1"
	helmAPI       = "helm.m.crossplane.io/v1beta1"
	kubernetesAPI = "kubernetes.m.crossplane.io/v1alpha1"
	iamAPI        = "iam.aws.m.upbound.io/v1beta1"
)

// identity is what a composed resource is, which its composition resource name
// alone decides. So a Usage can name a resource that isn't composed yet.
type identity struct {
	apiVersion, kind string
	suffix           string // of metadata.name, after spec.parameters.id
}

// name doesn't depend on the XR's name: spec.parameters.id is what finds a
// control plane again.
func (i identity) name(id string) string {
	if i.suffix == "" {
		return id
	}
	return id + "-" + i.suffix
}

var identities = map[resource.Name]identity{
	keyNetwork: {platformAPI, "Network", ""},
	keyCluster: {platformAPI, "EKS", ""},

	keyUXPRelease:         {helmAPI, "Release", "uxp"},
	keyCertManagerRelease: {helmAPI, "Release", "certmanager"},

	keyEnvoyGatewayRelease: {helmAPI, "Release", "envoy-gateway"},
	keyEnvoyProxy:          {kubernetesAPI, "Object", "envoy-proxy-config"},
	keyGatewayClass:        {kubernetesAPI, "Object", "gateway-class"},

	keyLBControllerRole:        {iamAPI, "Role", "lb-controller"},
	keyLBControllerPolicy:      {iamAPI, "Policy", "lb-controller"},
	keyLBControllerAttachment:  {iamAPI, "RolePolicyAttachment", "lb-controller-attach"},
	keyLBControllerPodIdentity: {"eks.aws.m.upbound.io/v1beta1", "PodIdentityAssociation", "lb-controller-pia"},
	keyLBControllerRelease:     {helmAPI, "Release", "lb-controller"},

	keyK8gbRelease: {helmAPI, "Release", "k8gb"},
	keyK8gbCoreDNS: {kubernetesAPI, "Object", "k8gb-coredns"},
	keyK8gbZone:    {kubernetesAPI, "Object", "k8gb-zone-delegation"},
	keyK8gbNudge:   {kubernetesAPI, "Object", "k8gb-bootstrap-nudge"},

	keyArgoCDRelease:        {helmAPI, "Release", "argocd"},
	keyArgoCDGateway:        {kubernetesAPI, "Object", "argocd-gateway"},
	keyArgoCDRoute:          {kubernetesAPI, "Object", "argocd-httproute"},
	keyArgoCDGatewayService: {kubernetesAPI, "Object", "argocd-gateway-service"},
	keyArgoCDIssuer:         {kubernetesAPI, "Object", "argocd-issuer"},
	keyArgoCDCertificate:    {kubernetesAPI, "Object", "argocd-cert"},
	keyArgoCDApplication:    {kubernetesAPI, "Object", "argocd-app"},

	keyBackupBucket:      {"s3.aws.m.upbound.io/v1beta1", "Bucket", "backup-bucket"},
	keyBackupConfig:      {kubernetesAPI, "Object", "backup-config"},
	keyBackupRBAC:        {kubernetesAPI, "Object", "backup-rbac"},
	keyBackupRBACBinding: {kubernetesAPI, "Object", "backup-rbac-binding"},
	keyBackupSchedule:    {kubernetesAPI, "Object", "backup-schedule"},

	keyOIDCProvider:           {iamAPI, "OpenIDConnectProvider", "oidc"},
	keyBackupRole:             {iamAPI, "Role", "backup-irsa"},
	keyBackupPolicy:           {iamAPI, "Policy", "backup-s3"},
	keyBackupPolicyAttachment: {iamAPI, "RolePolicyAttachment", "backup-attach"},
	keyBackupServiceAccount:   {kubernetesAPI, "Object", "backup-sa"},
	keyControllerRestart:      {kubernetesAPI, "Object", "controller-restart"},

	keyBackupSourceConfig: {kubernetesAPI, "Object", "backup-source-config"},
	keyBackupRestore:      {kubernetesAPI, "Object", "backup-restore"},

	keyLicenseSecret: {kubernetesAPI, "Object", "uxp-license-secret"},
	keyLicense:       {kubernetesAPI, "Object", "uxp-license"},

	keyVPARelease:           {helmAPI, "Release", "vpa"},
	keyMetricsServerRelease: {helmAPI, "Release", "metrics-server"},

	keyKnativeOperatorRelease:  {helmAPI, "Release", "knative-operator"},
	keyKnativeServingNamespace: {kubernetesAPI, "Object", "knative-serving-ns"},
	keyKnativeServing:          {kubernetesAPI, "Object", "knative-serving-cr"},

	keyRuntimeConfig: {kubernetesAPI, "Object", "upbound-runtime-config"},
}

func identityOf(key resource.Name) (identity, error) {
	if k8gbEIPKey.MatchString(string(key)) {
		return identity{"ec2.aws.m.upbound.io/v1beta1", "EIP", string(key)}, nil
	}
	if strings.HasPrefix(string(key), "usage-") {
		return identity{"protection.crossplane.io/v1beta1", "Usage", string(key)}, nil
	}
	if id, ok := identities[key]; ok {
		return id, nil
	}
	return identity{}, errors.Errorf("no identity is recorded for the resource %s", key)
}

// objectName is the metadata.name of a composed resource.
func (p *parameters) objectName(key resource.Name) string {
	return identities[key].name(p.id)
}
