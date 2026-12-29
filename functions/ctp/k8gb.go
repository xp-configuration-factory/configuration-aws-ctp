package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	ec2v1beta1 "dev.upbound.io/models/io/upbound/m/aws/ec2/v1beta1"
)

// The names that k8gb expects: its CoreDNS Service has to be k8gb-coredns in the
// namespace k8gb, so the Helm release has to be k8gb.
const (
	k8gbNamespace      = "k8gb"
	k8gbHelmRelease    = "k8gb"
	k8gbCoreDNSService = "k8gb-coredns"
	k8gbZoneConfigMap  = "k8gb-zone-delegation"
)

// nudgeInterval is how often the nudge changes while k8gb's zone is missing. It
// is above the 60 s that the zones of AWS's load balancers let a resolver cache
// that a name doesn't exist, so that every attempt asks again. It is also above
// the 60 s after which Crossplane runs this function again, so that no interval
// is skipped.
const nudgeInterval = 2 * time.Minute

// An elasticIP is an address of k8gb's CoreDNS that AWS has allocated.
type elasticIP struct{ allocationID, publicIP string }

// nudge is the state of the Service that restarts k8gb's bootstrap.
type nudge struct {
	composed bool
	interval string // the start of the current interval; empty: idle
}

// readK8gb reads the state of k8gb and of the other clusters that serve its zone.
func (in *input) readK8gb(controlPlanes []*unstructured.Unstructured, now time.Time) {
	if !in.k8gb.enabled {
		return
	}
	in.k8gbPeerGeoTags = strings.Join(k8gbPeerGeoTags(in.parameters, controlPlanes), ",")
	for i := range in.publicSubnets() {
		ip := elasticIP{
			allocationID: in.observedString(keyK8gbEIP(i), "status.atProvider.allocationId"),
			publicIP:     in.observedString(keyK8gbEIP(i), "status.atProvider.publicIp"),
		}
		if ip.allocationID != "" && ip.publicIP != "" {
			in.k8gbEIPs = append(in.k8gbEIPs, ip)
		}
	}
	in.coreDNSEndpoint = loadBalancerEndpoint(in.observedManifest(keyK8gbCoreDNS))

	// Only the modes that push updates nudge. ObserveOnly keeps an Object that
	// has read the Service. Deprovision composes none, so one that exists goes.
	in.k8gbNudge.composed = in.updates() ||
		in.managementMode == modeObserveOnly && len(in.observedManifest(keyK8gbNudge)) > 0
	// The load balancer has its name, but k8gb hasn't written its zone.
	zone := in.observedManifest(keyK8gbZone)
	data, _ := zone["data"].(map[string]any)
	if in.updates() && in.coreDNSEndpoint != "" && len(zone) > 0 && len(data) == 0 {
		in.k8gbNudge.interval = now.UTC().Truncate(nudgeInterval).Format(time.RFC3339)
	}
}

// hasK8gbEIPs reports whether every address of CoreDNS is allocated. Without a
// public subnet there is none, and a load balancer can't face the internet.
func (in *input) hasK8gbEIPs() bool {
	return len(in.k8gbEIPs) > 0 && len(in.k8gbEIPs) == in.publicSubnets()
}

func loadBalancerEndpoint(service map[string]any) string {
	first := "status.loadBalancer.ingress[0]"
	if hostname := stringAt(service, first+".hostname"); hostname != "" {
		return hostname
	}
	return stringAt(service, first+".ip")
}

// k8gbPeerGeoTags are the sorted geo tags of the other ControlPlanes that serve
// the same zone with k8gb. Peers in other clouds aren't visible here; the fleet's
// DNS layer adds them.
func k8gbPeerGeoTags(p *parameters, controlPlanes []*unstructured.Unstructured) []string {
	tags := map[string]bool{}
	for _, c := range controlPlanes {
		parameter := func(path string) string { return stringAt(c.Object, "spec.parameters."+path) }
		id := parameter("id")
		if id == "" || id == p.id || parameter("k8gb.enabled") != "yes" || parameter("k8gb.dnsZone") != p.k8gb.dnsZone {
			continue
		}
		if tag := k8gbGeoTag(parameter("k8gb.clusterGeoTag"), parameter("region"), id); tag != p.k8gb.geoTag {
			tags[tag] = true
		}
	}
	return slices.Sorted(maps.Keys(tags))
}

// k8gb is the global load balancer by DNS (docs/gslb-dns-architecture.md): its
// operator, and a CoreDNS that a network load balancer exposes on port 53, for
// UDP and TCP. It only serves its zone. The delegation in the parent zone is
// written by whoever reads the XR's status.
type k8gb struct{ noValidate }

func (k8gb) Build(in *input) (built, error) {
	if !in.k8gb.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{
		// This Object kept its name from the time when it only observed: another
		// name would create it again.
		keyK8gbCoreDNS: watched(in, loadBalancerGate(in.parameters), map[string]any{
			"apiVersion": "v1",
			"kind":       "Service",
			"metadata":   map[string]any{"name": k8gbCoreDNSService, "namespace": k8gbNamespace},
		}),
		keyK8gbZone: k8gbZone(in),
	}
	edges := []usageEdge{
		clusterOutlives("usage-k8gb-eks", keyK8gbRelease,
			"k8gb Release must finish uninstalling before the EKS cluster is deleted"),
		clusterOutlives("usage-k8gb-coredns-eks", keyK8gbCoreDNS,
			"k8gb CoreDNS observe Object must be removed before the EKS cluster is deleted"),
		clusterOutlives("usage-k8gb-zone-delegation-eks", keyK8gbZone,
			"k8gb zone ConfigMap observe Object must be removed before the EKS cluster is deleted"),
		// Uninstalling k8gb deletes the CoreDNS Service but doesn't wait for it.
		// The Object that watches the Service does, so both keep the controller
		// and the addresses.
		{
			Key: "usage-lbcontroller-k8gb", Of: keyLBControllerRelease, By: keyK8gbRelease, ofNamespaceUnset: true,
			Reason: "AWS Load Balancer Controller must outlive the k8gb Release so it deletes the CoreDNS NLB (and frees its EIPs) before the controller is removed",
		},
		{
			Key: "usage-lbcontroller-k8gb-coredns", Of: keyLBControllerRelease, By: keyK8gbCoreDNS,
			Reason: "AWS Load Balancer Controller must outlive the k8gb CoreDNS Service so it deletes its NLB",
		},
	}

	// AWS refuses to release an address that a load balancer still has.
	for i := range in.publicSubnets() {
		key := keyK8gbEIP(i)
		models[key] = k8gbEIP(in, key)
		edges = append(edges,
			usageEdge{
				Key: "usage-" + key + "-release", Of: key, By: keyK8gbRelease,
				Reason: "CoreDNS Elastic IP must be released only after the k8gb Release (and its NLB) is gone",
			},
			usageEdge{
				Key: "usage-" + key + "-coredns", Of: key, By: keyK8gbCoreDNS,
				Reason: "CoreDNS Elastic IP must be released only after the CoreDNS Service (and its NLB) is gone",
			})
	}

	var messages []string
	if in.publicSubnets() == 0 {
		// No gate, but what the user asked for: the addresses go too, and AWS
		// doesn't release one while a load balancer has it.
		messages = []string{"k8gb-release: composed once the network has a public subnet"}
	} else {
		// The load balancer has to be created with its addresses: adding them later
		// replaces it.
		models[keyK8gbRelease] = k8gbRelease(in)
		messages = gate(in, models, in.hasK8gbEIPs(), fmt.Sprintf("every Elastic IP of its CoreDNS is allocated (%d of %d)",
			len(in.k8gbEIPs), in.publicSubnets()), keyK8gbRelease)
	}

	if in.k8gbNudge.composed {
		models[keyK8gbNudge] = k8gbNudge(in)
		edges = append(edges, clusterOutlives("usage-k8gb-bootstrap-nudge-eks", keyK8gbNudge,
			"k8gb bootstrap nudge Object must be removed before the EKS cluster is deleted"))
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages, edges: edges}, err
}

// k8gbEIP is a fixed address of CoreDNS, so that the parent zone can name it in
// an A record.
func k8gbEIP(in *input, key resource.Name) *ec2v1beta1.EIP {
	return &ec2v1beta1.EIP{
		Spec: &ec2v1beta1.EIPSpec{
			ProviderConfigRef: awsProviderConfig[ec2v1beta1.EIPSpecProviderConfigRef](in),
			ForProvider: &ec2v1beta1.EIPSpecForProvider{
				Domain: ptr.To("vpc"),
				Region: ptr.To(in.region),
				Tags:   identityTags(in, key),
			},
		},
	}
}

func k8gbRelease(in *input) *helmv1beta1.Release {
	const allocationsAnnotation = "service.beta.kubernetes.io/aws-load-balancer-eip-allocations"
	// Without some of its addresses the load balancer would be replaced. So it
	// keeps the ones it has until all are known.
	allocations := in.observedString(keyK8gbRelease,
		"spec.forProvider.values.coredns.service.annotations["+allocationsAnnotation+"]")
	if in.hasK8gbEIPs() {
		var ids []string
		for _, ip := range in.k8gbEIPs {
			ids = append(ids, ip.allocationID)
		}
		allocations = strings.Join(ids, ",")
	}
	service := networkLoadBalancerAnnotations()
	// Without this the controller builds a listener for UDP only.
	service["service.beta.kubernetes.io/aws-load-balancer-enable-tcp-udp-listener"] = "true"
	// The order doesn't matter, because a new address belongs to no zone. The
	// number does: it has to be that of the public subnets.
	setKnown(service, allocationsAnnotation, allocations)

	annotations := readyOnceDeployed(in, keyK8gbRelease)
	annotations[externalNameAnnotation] = k8gbHelmRelease
	r := release(in, annotations, &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("k8gb", "https://www.k8gb.io", k8gbVersion),
		Namespace:           ptr.To(k8gbNamespace),
		SkipCreateNamespace: ptr.To(false),
		// CoreDNS is ready only once k8gb has written its zone, which needs the
		// DNS name of the load balancer to resolve. That can take longer than
		// Helm waits. The Object for the zone tells when it is done.
		Wait: ptr.To(false),
		Values: &map[string]any{
			"k8gb": map[string]any{
				"deployCrds":             true,
				"deployRbac":             true,
				"clusterGeoTag":          in.k8gb.geoTag,
				"extGslbClustersGeoTags": in.k8gbPeerGeoTags,
				"dnsZones": []any{
					map[string]any{"loadBalancedZone": in.k8gb.dnsZone, "parentZone": in.k8gb.parentZone},
				},
				"edgeDNSServers": []any{"1.1.1.1"},
			},
			"extdns": map[string]any{"enabled": false},
			"coredns": map[string]any{
				"serviceType": "LoadBalancer",
				"service":     map[string]any{"annotations": service},
			},
		},
	})
	// Without a limit provider-helm leaves a failed or interrupted installation
	// as it is. With one it uninstalls and tries again.
	r.Spec.RollbackLimit = ptr.To[int32](3)
	return r
}

// k8gbZone watches the ConfigMap with k8gb's zone. The chart creates it empty,
// and k8gb fills it once it knows the addresses of its CoreDNS. The XR becomes
// ready only then, in the modes that also nudge: in the others nothing would
// help a zone that stays empty.
func k8gbZone(in *input) *kubernetesv1alpha1.Object {
	o := watched(in, []string{"Observe"}, map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": k8gbZoneConfigMap, "namespace": k8gbNamespace},
	})
	o.Spec.Readiness = &kubernetesv1alpha1.ObjectSpecReadiness{
		Policy: ptr.To(kubernetesv1alpha1.ObjectSpecReadinessPolicy("SuccessfulCreate")),
	}
	if in.updates() {
		o.Spec.Readiness = &kubernetesv1alpha1.ObjectSpecReadiness{
			Policy:   ptr.To(kubernetesv1alpha1.ObjectSpecReadinessPolicy("DeriveFromCelQuery")),
			CelQuery: ptr.To("has(object.data) && size(object.data) > 0"),
		}
	}
	return o
}

// k8gbNudge is a Service without a purpose of its own, whose updates make k8gb
// start its bootstrap again.
//
// k8gb v0.20.0 looks up the DNS name of its load balancer once. If that doesn't
// resolve yet it gives up, and the zone stays empty for about ten hours. It
// starts again on an update of any Service in the cluster with this label, but
// reads the CoreDNS Service only in its own namespace. So this one is in
// default, which always exists, and is never taken for CoreDNS. It can go once
// k8gb tries again by itself.
func k8gbNudge(in *input) *kubernetesv1alpha1.Object {
	annotations := map[string]any{"upbound.io/k8gb-bootstrap": "idle"}
	if in.k8gbNudge.interval != "" {
		annotations["upbound.io/k8gb-bootstrap"] = "nudging"
		annotations["upbound.io/k8gb-bootstrap-nudge"] = in.k8gbNudge.interval
	}
	return object(in, map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":        "k8gb-bootstrap-nudge",
			"namespace":   "default",
			"labels":      map[string]any{"app.kubernetes.io/name": "coredns"},
			"annotations": annotations,
		},
		// No address, no endpoints, no traffic. A headless Service needs no ports.
		"spec": map[string]any{"clusterIP": "None"},
	})
}
