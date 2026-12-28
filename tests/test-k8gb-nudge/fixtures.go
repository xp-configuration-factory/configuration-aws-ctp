package main

import (
	"maps"
	"slices"
	"strings"
)

type (
	obj  = map[string]any
	list = []any
)

const objectAPIVersion = "kubernetes.m.crossplane.io/v1alpha1"

// merge is the union of objects. A key of a later one replaces the same key of an earlier one, as a whole.
func merge(objs ...obj) obj {
	out := obj{}
	for _, o := range objs {
		maps.Copy(out, o)
	}
	return out
}

// xr is a ControlPlane with k8gb on. Its name is its id, and it has no namespace.
func xr(managementMode string) obj {
	parameters := obj{
		"id":      "test-cp",
		"region":  "us-east-1",
		"version": "1.34",
		"nodes":   obj{"count": 2, "instanceType": "t3.small"},
		"k8gb":    obj{"enabled": "yes", "dnsZone": "gslb.example.com", "parentZone": "example.com"},
	}
	if managementMode != "" {
		parameters["managementMode"] = managementMode
	}
	return obj{
		"apiVersion": "aws.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   obj{"name": "test-cp"},
		"spec":       obj{"parameters": parameters},
	}
}

// --- What is observed ---

// observed is an Object as Crossplane reads it back, found by its composition resource name key.
func observed(name, key string, fields obj) obj {
	return merge(obj{
		"apiVersion": objectAPIVersion,
		"kind":       "Object",
		"metadata": obj{
			"name":        name,
			"namespace":   "default",
			"annotations": obj{"crossplane.io/composition-resource-name": key},
		},
	}, fields)
}

// read is the status of an Object that has read this manifest from the cluster.
func read(manifest obj) obj { return obj{"status": obj{"atProvider": obj{"manifest": manifest}}} }

// coreDNSWithLoadBalancer is the Object of the CoreDNS Service, whose load balancer has its hostname.
func coreDNSWithLoadBalancer() obj {
	return observed("test-cp-k8gb-coredns", "k8gb-coredns-observe", read(obj{
		"status": obj{"loadBalancer": obj{"ingress": list{
			obj{"hostname": "k8gb-nlb-abc123.elb.us-east-1.amazonaws.com"},
		}}},
	}))
}

var zoneData = obj{"gslb-example-com.conf": "gslb.example.com:5353 {\n  import k8gbplugins\n}\n"}

// observedZone is the Object of the zone's ConfigMap. The ConfigMap is empty unless fields has its data.
func observedZone(fields obj) obj {
	return observed("test-cp-k8gb-zone-delegation", "k8gb-zone-delegation-observe", read(merge(obj{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   obj{"name": "k8gb-zone-delegation", "namespace": "k8gb"},
	}, fields)))
}

// leftoverNudge is a nudge Object that has read its Service, which an earlier reconcile left nudging.
func leftoverNudge() obj {
	return observed("test-cp-k8gb-bootstrap-nudge", "k8gb-bootstrap-nudge", read(obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": obj{
			"name":      "k8gb-bootstrap-nudge",
			"namespace": "default",
			"annotations": obj{
				"upbound.io/k8gb-bootstrap":       "nudging",
				"upbound.io/k8gb-bootstrap-nudge": "2026-10-19T12:02:00Z",
			},
		},
	}))
}

// unreadNudge is a nudge Object that has never read its Service.
func unreadNudge() obj {
	return observed("test-cp-k8gb-bootstrap-nudge", "k8gb-bootstrap-nudge", nil)
}

// --- What is expected ---

// object expects an Object with at least this spec, in the namespace if one is given.
func object(name, namespace string, spec obj) obj {
	metadata := obj{"name": name}
	if namespace != "" {
		metadata["namespace"] = namespace
	}
	return obj{"apiVersion": objectAPIVersion, "kind": "Object", "metadata": metadata, "spec": spec}
}

// usage expects a Usage, with at least this spec if one is given.
func usage(name string, spec obj) obj {
	out := obj{"apiVersion": "protection.crossplane.io/v1beta1", "kind": "Usage", "metadata": obj{"name": name}}
	if spec != nil {
		out["spec"] = spec
	}
	return out
}

// The readiness of the Object of the zone's ConfigMap: gated on the zone, or not.
var (
	readyOnceWritten = obj{
		"policy":   "DeriveFromCelQuery",
		"celQuery": "has(object.data) && size(object.data) > 0",
	}
	readyOnceCreated = obj{"policy": "SuccessfulCreate"}
)

// annotated is the spec of an Object whose manifest has these annotations.
func annotated(annotations obj) obj {
	return obj{"forProvider": obj{"manifest": obj{"metadata": obj{"annotations": annotations}}}}
}

// idle are the annotations of the nudge Service while it doesn't nudge: the time bucket is absent.
var idle = obj{
	"upbound.io/k8gb-bootstrap":                              "idle",
	"(contains(keys(@), 'upbound.io/k8gb-bootstrap-nudge'))": false,
}

// While nudging, the annotation is the start of a 2m bucket (the time of the reconcile rounded down to 2m), so
// truncating it to 2m doesn't change it.
const (
	nudgeBucket = "time_parse('2006-01-02T15:04:05Z', " +
		`spec.forProvider.manifest.metadata.annotations."upbound.io/k8gb-bootstrap-nudge")`
	nudgeBucketIsFloor = "(time_truncate(" + nudgeBucket + ", '2m') == " + nudgeBucket + ")"
)

// nudging expects the nudge Object to nudge, with these management policies.
func nudging(policies list) obj {
	return merge(
		object("test-cp-k8gb-bootstrap-nudge", "",
			merge(obj{"managementPolicies": policies}, annotated(obj{"upbound.io/k8gb-bootstrap": "nudging"}))),
		obj{nudgeBucketIsFloor: true},
	)
}

// composes expects the XR to compose exactly these resources, each "<kind> <name>", in the order Crossplane writes them.
func composes(resources []string) obj {
	refs := make(list, 0, len(resources))
	for _, r := range resources {
		kind, name, _ := strings.Cut(r, " ")
		refs = append(refs, obj{"kind": kind, "name": name})
	}
	return obj{
		"apiVersion": "aws.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   obj{"name": "test-cp"},
		"spec":       obj{"crossplane": obj{"resourceRefs": refs}},
	}
}

// withNudge is what the XR composes while the Elastic IPs aren't allocated.
var withNudge = []string{
	"EKS test-cp",
	"Network test-cp",
	"EIP test-cp-k8gb-eip-0",
	"EIP test-cp-k8gb-eip-1",
	"EIP test-cp-k8gb-eip-2",
	"Release test-cp-certmanager",
	"Release test-cp-envoy-gateway",
	"Release test-cp-uxp",
	"Policy test-cp-lb-controller",
	"RolePolicyAttachment test-cp-lb-controller-attach",
	"Role test-cp-lb-controller",
	"Object test-cp-k8gb-bootstrap-nudge",
	"Object test-cp-k8gb-coredns",
	"Object test-cp-k8gb-zone-delegation",
	"Usage test-cp-usage-eks-network",
	"Usage test-cp-usage-envoy-gateway-eks",
	"Usage test-cp-usage-envoy-gateway-envoy-proxy-config",
	"Usage test-cp-usage-envoy-gateway-gateway-class",
	"Usage test-cp-usage-envoy-proxy-config-eks",
	"Usage test-cp-usage-gateway-class-eks",
	"Usage test-cp-usage-k8gb-bootstrap-nudge-eks",
	"Usage test-cp-usage-k8gb-coredns-eks",
	"Usage test-cp-usage-k8gb-eip-0-coredns",
	"Usage test-cp-usage-k8gb-eip-0-release",
	"Usage test-cp-usage-k8gb-eip-1-coredns",
	"Usage test-cp-usage-k8gb-eip-1-release",
	"Usage test-cp-usage-k8gb-eip-2-coredns",
	"Usage test-cp-usage-k8gb-eip-2-release",
	"Usage test-cp-usage-k8gb-eks",
	"Usage test-cp-usage-k8gb-zone-delegation-eks",
	"Usage test-cp-usage-lb-controller-attach-release",
	"Usage test-cp-usage-lb-controller-pia-release",
	"Usage test-cp-usage-lb-controller-policy-release",
	"Usage test-cp-usage-lb-controller-role-release",
	"Usage test-cp-usage-lbcontroller-eks",
	"Usage test-cp-usage-lbcontroller-envoy-gateway",
	"Usage test-cp-usage-lbcontroller-k8gb",
	"Usage test-cp-usage-lbcontroller-k8gb-coredns",
	"Usage test-cp-usage-release-eks",
}

// withoutNudge is the same without the nudge Object and its Usage.
func withoutNudge() []string {
	nudge := []string{"Object test-cp-k8gb-bootstrap-nudge", "Usage test-cp-usage-k8gb-bootstrap-nudge-eks"}
	return slices.DeleteFunc(slices.Clone(withNudge), func(r string) bool { return slices.Contains(nudge, r) })
}
