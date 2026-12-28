package main

// What the cases share: the XR, the resources that are observed, and short forms for the expectations. A case spells out
// only what it is about.

import "maps"

type (
	obj  = map[string]any
	list = []any
)

type resourceType struct{ apiVersion, kind string }

// ref names a composed resource.
type ref struct {
	resourceType
	name string
}

var (
	controlPlaneType = resourceType{"aws.platform.upbound.io/v1alpha1", "ControlPlane"}
	networkType      = resourceType{"aws.platform.upbound.io/v1alpha1", "Network"}
	eksType          = resourceType{"aws.platform.upbound.io/v1alpha1", "EKS"}

	releaseType = resourceType{"helm.m.crossplane.io/v1beta1", "Release"}
	objectType  = resourceType{"kubernetes.m.crossplane.io/v1alpha1", "Object"}
	usageType   = resourceType{"protection.crossplane.io/v1beta1", "Usage"}

	bucketType         = resourceType{"s3.aws.m.upbound.io/v1beta1", "Bucket"}
	eipType            = resourceType{"ec2.aws.m.upbound.io/v1beta1", "EIP"}
	podIdentityType    = resourceType{"eks.aws.m.upbound.io/v1beta1", "PodIdentityAssociation"}
	roleType           = resourceType{"iam.aws.m.upbound.io/v1beta1", "Role"}
	policyType         = resourceType{"iam.aws.m.upbound.io/v1beta1", "Policy"}
	roleAttachmentType = resourceType{"iam.aws.m.upbound.io/v1beta1", "RolePolicyAttachment"}
	oidcProviderType   = resourceType{"iam.aws.m.upbound.io/v1beta1", "OpenIDConnectProvider"}
)

const (
	resourceName = "crossplane.io/composition-resource-name"
	externalName = "crossplane.io/external-name"
)

// The management policies of each managementMode but Full, which is "*".
var (
	provisionPolicies   = list{"Observe", "Create", "Update", "LateInitialize"}
	deprovisionPolicies = list{"Create", "Delete", "Observe"}
	observePolicies     = list{"Observe"}
)

// merge is the union of objects. A key of a later one replaces the same key of an earlier one, as a whole.
func merge(objs ...obj) obj {
	out := obj{}
	for _, o := range objs {
		maps.Copy(out, o)
	}
	return out
}

// --- The XR ---

func controlPlane(metadata, parameters obj) obj {
	return obj{
		"apiVersion": controlPlaneType.apiVersion,
		"kind":       controlPlaneType.kind,
		"metadata":   metadata,
		"spec":       obj{"parameters": parameters},
	}
}

// xr is a small ControlPlane, with the given parameters on top. Its name is its id, and it has no namespace.
func xr(parameters obj) obj { return xrAs(obj{"name": "test-cp"}, parameters) }

func xrAs(metadata, parameters obj) obj {
	return controlPlane(metadata, merge(obj{
		"id":      "test-cp",
		"region":  "us-east-1",
		"version": "1.34",
		"nodes":   obj{"count": 2, "instanceType": "t3.small"},
	}, parameters))
}

// The add-ons, as most cases enable them.
var (
	backupOn = obj{"enabled": "yes", "location": "arn:aws:s3:::my-backup-bucket"}
	k8gbOn   = obj{"enabled": "yes", "dnsZone": "gslb.example.com", "parentZone": "example.com"}
	argoCDOn = obj{"enabled": "yes", "hostname": "argocd.example.com", "url": "https://github.com/example/apps"}
)

// --- What is observed ---

// observed is a resource as Crossplane reads it back, found by the composition resource name key.
func observed(t resourceType, name, key string, fields obj) obj {
	return observedAs(t, obj{"name": name, "namespace": "default", "annotations": obj{resourceName: key}}, fields)
}

func observedAs(t resourceType, metadata, fields obj) obj {
	return merge(obj{"apiVersion": t.apiVersion, "kind": t.kind, "metadata": metadata}, fields)
}

// deployed is the status of a Helm release that is installed.
var deployed = obj{"atProvider": obj{"state": "deployed"}}

func deployedRelease(name, key string) obj {
	return observed(releaseType, name, key, obj{"status": deployed})
}

func deployedChart(name, key, chart, repository, version string) obj {
	return observed(releaseType, name, key, obj{
		"spec":   chartSpec(chart, repository, version),
		"status": deployed,
	})
}

func chartSpec(chart, repository, version string) obj {
	return forProvider(obj{"chart": obj{"name": chart, "repository": repository, "version": version}})
}

// observedCluster is the EKS with what it reports in status.eks.
func observedCluster(eks obj) obj {
	return observed(eksType, "test-cp", "eks-cluster", obj{
		"spec":   parameters(obj{"id": "test-cp"}),
		"status": obj{"eks": eks},
	})
}

// allocatedEIPs are the Elastic IPs of the three default public subnets.
func allocatedEIPs() list {
	eip := func(name, key, allocationID, publicIP string) obj {
		return observed(eipType, name, key, obj{
			"status": obj{"atProvider": obj{"allocationId": allocationID, "publicIp": publicIP}},
		})
	}
	return list{
		eip("test-cp-k8gb-eip-0", "k8gb-eip-0", "eipalloc-000", "52.0.0.1"),
		eip("test-cp-k8gb-eip-1", "k8gb-eip-1", "eipalloc-001", "52.0.0.2"),
		eip("test-cp-k8gb-eip-2", "k8gb-eip-2", "eipalloc-002", "52.0.0.3"),
	}
}

func isReady() obj { return obj{"type": "Ready", "status": "True"} }

// --- What is expected ---

// exists expects the resource, whatever is in it.
func exists(t resourceType, name string) obj {
	return obj{"apiVersion": t.apiVersion, "kind": t.kind, "metadata": obj{"name": name}}
}

// expect expects the resource with at least this spec.
func expect(t resourceType, name string, spec obj) obj {
	return merge(exists(t, name), obj{"spec": spec})
}

// expectImported expects the resource with this external name.
func expectImported(t resourceType, name, external string) obj {
	return merge(exists(t, name), obj{"metadata": obj{"name": name, "annotations": obj{externalName: external}}})
}

// expectXR expects the XR itself. fields are its spec and its status.
func expectXR(fields obj) obj { return merge(exists(controlPlaneType, "test-cp"), fields) }

func parameters(p obj) obj    { return obj{"parameters": p} }
func forProvider(p obj) obj   { return obj{"forProvider": p} }
func manifest(m obj) obj      { return forProvider(obj{"manifest": m}) }
func status(cp obj) obj       { return obj{"status": obj{"controlplane": cp}} }
func composes(refs list) obj  { return obj{"spec": obj{"crossplane": obj{"resourceRefs": refs}}} }
func policies(p list) obj     { return obj{"managementPolicies": p} }
func conditions(c ...any) obj { return status(obj{"conditions": list(c)}) }
func uxpManagerArgs(a list) obj {
	return uxpManagerValues(obj{"args": a})
}
func uxpManagerValues(m obj) obj {
	return forProvider(obj{"values": obj{"upbound": obj{"manager": m}}})
}

// roleAnnotation gives a pod of the annotated service account its IAM role.
func roleAnnotation(arn string) obj { return obj{"eks.amazonaws.com/role-arn": arn} }

// identityTags are what an import finds an AWS resource by.
func identityTags(id, resource string) obj {
	return obj{"upbound.io/ctp-id": id, "upbound.io/ctp-resource": resource}
}

// outlives is the spec of a Usage: `of` isn't deleted before `by` is gone.
func outlives(of, by obj) obj { return obj{"of": of, "by": by, "replayDeletion": true} }

func side(kind, name string) obj { return obj{"kind": kind, "resourceRef": obj{"name": name}} }

// smallest is what the smallest XR composes: with id test-cp and every add-on off.
var smallest = []ref{
	{networkType, "test-cp"},
	{eksType, "test-cp"},
	{releaseType, "test-cp-uxp"},
	{releaseType, "test-cp-certmanager"},
	{usageType, "test-cp-usage-release-eks"},
	{usageType, "test-cp-usage-eks-network"},
}
