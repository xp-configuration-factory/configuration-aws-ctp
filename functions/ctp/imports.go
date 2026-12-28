package main

import (
	"cmp"
	"fmt"
	"hash/crc32"
	"maps"
	"slices"
	"strings"

	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/crossplane/function-sdk-go/resource"
)

// This file finds the external names of the AWS resources that an earlier
// control plane left behind.
//
// AWS assigns most identifiers, so a management cluster without prior state
// can't know them. The import Composition derives filters from
// spec.parameters.id, queries AWS with function-aws-query, and leaves the
// results in the context. Given an external name, Crossplane observes a resource
// instead of creating it.
//
// Two kinds of query are needed. The Tagging API covers every type that takes
// tags, but goes on returning deleted resources, which makes a name ambiguous.
// An EC2 describe returns only what is live, and has the associations of a route
// table, which no other API indexes. So it wins for the two types it covers.
//
// Nothing in the context is trusted. upbound.io/ctp-resource is an ordinary AWS
// tag, and its value picks the resource that an identifier lands on. So every
// entry is checked against this XR's upbound.io/ctp-id and against the names
// that this configuration composes. Ambiguity is refused, never guessed.

// discovery is what the queries found. It is nil where nothing was imported: on
// the default Composition.
type discovery struct {
	Tagged      []taggedResource `json:"tagged"`      // Tagging API GetResources
	Subnets     []liveSubnet     `json:"subnets"`     // EC2 DescribeSubnets
	RouteTables []liveRouteTable `json:"routeTables"` // EC2 DescribeRouteTables
}

type taggedResource struct {
	ARN  string            `json:"arn"`
	Tags map[string]string `json:"tags"`
}

type liveSubnet struct {
	ID    string            `json:"subnetId"`
	VPCID string            `json:"vpcId"`
	Tags  map[string]string `json:"tags"`
}

type liveRouteTable struct {
	ID           string            `json:"routeTableId"`
	VPCID        string            `json:"vpcId"`
	Tags         map[string]string `json:"tags"`
	Routes       []liveRoute       `json:"routes"`
	Associations []liveAssociation `json:"associations"`
}

type liveRoute struct {
	Destination string `json:"destinationCidrBlock"`
	GatewayID   string `json:"gatewayId"`
	State       string `json:"state"`
}

type liveAssociation struct {
	ID       string `json:"routeTableAssociationId"`
	SubnetID string `json:"subnetId"`
	State    string `json:"state"`
	Main     bool   `json:"main"`
}

// readDiscovery is nil when the context has no import.
func readDiscovery(req *fnv1.RunFunctionRequest) (*discovery, error) {
	v, ok := request.GetContextKey(req, importContextKey)
	if !ok || len(v.GetStructValue().GetFields()) == 0 {
		return nil, nil
	}
	d := &discovery{}
	if err := convertViaJSON(d, v); err != nil {
		return nil, errors.Wrapf(err, "cannot convert context %s", importContextKey)
	}
	return d, nil
}

// The composition resource names of the Network and the EKS that a discovered
// or derived identifier can be for. Both reject a name they don't compose and
// abort, so what isn't listed here is never handed on.
const (
	importVPC           = "vpc"
	importGateway       = "igw"
	importRouteTable    = "rt"
	importRoute         = "route"
	importSecurityGroup = "sg"

	importEBSCSIDriverPodIdentity = "ebsCSIDriverPodIdentityAssociation"
)

// legacySecurityGroupRules mirrors the two rules that configuration-aws-network
// composes.
var legacySecurityGroupRules = map[string]securityGroupRule{
	"sgr-postgres": {fromPort: 5432, toPort: 5432, protocol: "tcp", direction: "ingress", cidrs: []string{anywhere}},
	"sgr-mysql":    {fromPort: 3306, toPort: 3306, protocol: "tcp", direction: "ingress", cidrs: []string{anywhere}},
}

const anywhere = "0.0.0.0/0"

var networkImportNames = []string{
	importVPC, importGateway, importRouteTable, importRoute, importSecurityGroup, "sgr-postgres", "sgr-mysql",
}

// clusterImportNames has no access entries: their names are a digest, and
// nothing discovers them.
var clusterImportNames = []string{
	"controlplaneRole", "kubernetesCluster", "clusterSecurityGroupImport", "kubernetesClusterAuth",
	"nodegroupRole", "nodeGroupPublic", "vpc-cni-addon", "ebsCSIDriverRole", importEBSCSIDriverPodIdentity,
	"aws-ebs-csi-driver-addon", "eks-pod-identity-agent-addon", "providerConfig-kubernetes", "providerConfig-helm",
}

// importable reports whether a resource that is composed here can get an
// external name from this function.
func importable(key resource.Name) bool {
	switch key {
	case keyLBControllerPodIdentity, keyLBControllerAttachment, keyOIDCProvider, keyBackupPolicyAttachment:
		return true
	}
	return k8gbEIPKey.MatchString(string(key))
}

// owned is the identity check. It must not fail open: an empty id owns nothing.
func owned(tags map[string]string, id string) bool {
	return id != "" && tags[ctpIDTag] == id
}

// externalNames maps composition resource names, those of the Network and the
// EKS included, to external names. Without an import it is empty, although some
// names need no query: with one of them derived wrongly, every existing control
// plane would get a duplicate, and nothing would be gained.
func (d *discovery) externalNames(in *input, clusterName string) map[string]string {
	if d == nil {
		return nil
	}
	names := map[string]string{}

	// Only unambiguous tag hits. A dead identifier is the duplicate that import
	// is there to prevent. Where a live resource vouches for a VPC or a gateway,
	// the dead ones are dropped first, so a deleted VPC neither hides the live
	// one nor stands in for it.
	live := d.liveVPCsAndGateways(in.id)
	for name, candidates := range d.taggedNames(in.id, clusterName) {
		if len(live[name]) > 0 {
			candidates = slices.DeleteFunc(candidates, func(c string) bool { return !live[name][c] })
		}
		if len(candidates) == 1 {
			names[name] = candidates[0]
		}
	}

	// The describes are the only source for what they cover. The route table
	// matters twice, because the route's name is derived from it.
	subnets := d.subnetNames(in.id, in.subnets)
	maps.Copy(names, subnets)
	maps.Copy(names, d.routeTableName(in.id))
	maps.Copy(names, d.associationNames(in.id, subnets))

	if group := names[importSecurityGroup]; group != "" {
		for name, rule := range legacySecurityGroupRules {
			names[name] = rule.externalName(group)
		}
	}
	// A route takes no tags and no API returns its id. It has to be
	// {route table}_{destination}: upjet builds the id of an aws_route from the
	// spec and ignores the annotation, so any other form is rewritten on every
	// reconcile. r-{route table}{hash} is Terraform's internal id.
	if table := names[importRouteTable]; table != "" {
		names[importRoute] = table + "_" + anywhere
	}

	if in.oidcProviderARN != "" {
		names[string(keyOIDCProvider)] = in.oidcProviderARN
	}
	if in.accountID != "" {
		names[string(keyBackupPolicyAttachment)] = in.objectName(keyBackupRole) + "/" + in.policyARN(keyBackupPolicy)
		names[string(keyLBControllerAttachment)] = in.objectName(keyLBControllerRole) + "/" + in.policyARN(keyLBControllerPolicy)
	}
	return names
}

// sweepAccepts reports whether the Tagging API may supply the identifier of the
// resource name, and arn is of the type that the name stands for. The check of
// the name keeps the value of a tag from picking any composed resource: a Release
// takes its external name as the name of the Helm release. The check of the type
// keeps a subnet that is tagged "vpc" from becoming the VPC.
//
// Subnets and the route table are absent on purpose. The Tagging API returns
// deleted ones for hours, so only the describes may supply them. A cluster that
// once resolved a dead subnet fails to be created for ever.
func sweepAccepts(name, arn string) bool {
	var want string
	switch name {
	case importVPC:
		want = "ec2:vpc"
	case importGateway:
		want = "ec2:internet-gateway"
	case importSecurityGroup:
		want = "ec2:security-group"
	case string(keyLBControllerPodIdentity), importEBSCSIDriverPodIdentity:
		want = "eks:podidentityassociation"
	default:
		if !k8gbEIPKey.MatchString(name) {
			return false
		}
		want = "ec2:elastic-ip"
	}
	return arnType(arn) == want
}

// arnType is <service>:<type> of arn:<partition>:<service>:<region>:<account>:<type>/<id>.
func arnType(arn string) string {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 {
		return ""
	}
	kind, _, ok := strings.Cut(parts[5], "/")
	if !ok {
		return ""
	}
	return parts[2] + ":" + kind
}

// arnIdentifier is the last segment of an ARN, after a slash or a colon.
func arnIdentifier(arn string) string {
	return arn[strings.LastIndexAny(arn, "/:")+1:]
}

// podIdentityCluster is the cluster in the ARN of a pod identity association,
// arn:aws:eks:<region>:<account>:podidentityassociation/<cluster>/<id>, or empty
// for any other ARN.
func podIdentityCluster(arn string) string {
	_, rest, _ := strings.Cut(arn, ":podidentityassociation/")
	cluster, _, _ := strings.Cut(rest, "/")
	return cluster
}

// taggedNames are the identifiers that the Tagging API has for each resource
// name. It is a list, because the API goes on returning deleted resources, whose
// tags are those of their live replacement.
//
// The query is filtered by the same id, but the check of it isn't redundant: the
// Tagging API has no guard against an empty filter, so with filters that can't be
// resolved it reads the whole region. Then this is the only boundary, and without
// it the VPC of another control plane would be the only candidate for "vpc".
func (d *discovery) taggedNames(id, clusterName string) map[string][]string {
	out := map[string][]string{}
	for _, r := range d.Tagged {
		name := r.Tags[ctpResourceTag]
		if !owned(r.Tags, id) || !sweepAccepts(name, r.ARN) {
			continue
		}
		// An association of another cluster is wrong whether or not it still
		// exists. This also settles the ambiguity that deleted associations
		// cause. Without an external name Crossplane creates the association,
		// AWS answers that it exists, and it never recovers. The cluster's name
		// is empty only with Generated names, before the cluster reports it.
		if cluster := podIdentityCluster(r.ARN); clusterName != "" && cluster != "" && cluster != clusterName {
			continue
		}
		if identifier := arnIdentifier(r.ARN); identifier != "" {
			out[name] = append(out[name], identifier)
		}
	}
	return out
}

// liveVPCsAndGateways are the ids that live subnets and route tables refer to.
// Neither type has a query of its own. They only narrow what the Tagging API
// found, and are never a source.
func (d *discovery) liveVPCsAndGateways(id string) map[string]map[string]bool {
	vpcs, gateways := map[string]bool{}, map[string]bool{}
	for _, s := range d.Subnets {
		if owned(s.Tags, id) && s.VPCID != "" {
			vpcs[s.VPCID] = true
		}
	}
	for _, t := range d.RouteTables {
		if !owned(t.Tags, id) {
			continue
		}
		if t.VPCID != "" {
			vpcs[t.VPCID] = true
		}
		for _, r := range t.Routes {
			if r.Destination == anywhere && r.State == "active" && strings.HasPrefix(r.GatewayID, "igw-") {
				gateways[r.GatewayID] = true
			}
		}
	}
	return map[string]map[string]bool{importVPC: vpcs, importGateway: gateways}
}

// subnetNames are the ids of the live subnets that the Network composes. Whoever
// may tag a subnet writes the name, so any other name is refused: a subnet tagged
// "vpc" would become the external name of the VPC.
func (d *discovery) subnetNames(id string, subnets []subnet) map[string]string {
	found := map[string][]string{}
	for _, s := range d.Subnets {
		name := s.Tags[ctpResourceTag]
		allowed := slices.ContainsFunc(subnets, func(want subnet) bool { return name == want.importName() })
		if owned(s.Tags, id) && allowed && s.ID != "" {
			found[name] = append(found[name], s.ID)
		}
	}
	return unambiguous(found)
}

func (d *discovery) routeTableName(id string) map[string]string {
	found := map[string][]string{}
	for _, t := range d.RouteTables {
		if owned(t.Tags, id) && t.Tags[ctpResourceTag] == importRouteTable && t.ID != "" {
			found[importRouteTable] = append(found[importRouteTable], t.ID)
		}
	}
	return unambiguous(found)
}

// associationNames are the ids of the route table associations. An association
// takes no tags, so it is found through its subnet. subnets are the ids of the
// subnets by resource name.
func (d *discovery) associationNames(id string, subnets map[string]string) map[string]string {
	bySubnetID := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(subnets)) {
		bySubnetID[subnets[name]] = name
	}
	found := map[string][]string{}
	for _, t := range d.RouteTables {
		// A route table that isn't ours, such as one that an operator added for a
		// NAT gateway, can have the association of one of our subnets. Importing
		// that one changes it: the next reconcile points the subnet at our route
		// table, and it loses its way out. Not imported, it fails loudly instead.
		if !owned(t.Tags, id) {
			continue
		}
		for _, a := range t.Associations {
			// AWS can leave the state out, and function-aws-query then writes "".
			if a.ID == "" || cmp.Or(a.State, "associated") != "associated" {
				continue
			}
			// Nothing composes the main association, and one that is imported
			// can't be deleted: that restores the original route table, which AWS
			// never returns.
			if a.Main {
				continue
			}
			if name, ok := bySubnetID[a.SubnetID]; ok {
				name = "rta-" + strings.TrimPrefix(name, "subnet-")
				found[name] = append(found[name], a.ID)
			}
		}
	}
	return unambiguous(found)
}

// unambiguous drops a name with more than one identifier. In a describe those
// are two live resources, a duplicate that an earlier run created: importing one
// strands the other. For associations it can also be a read that straddles a
// replacement, since the pages of the describe aren't one snapshot.
func unambiguous(found map[string][]string) map[string]string {
	out := map[string]string{}
	for name, ids := range found {
		if len(ids) == 1 {
			out[name] = ids[0]
		}
	}
	return out
}

// importSuffix is what configuration-aws-network derives the composition
// resource names of a subnet and its association from: <zone>-<cidr>-<type>. The
// XRD of the Network documents it.
func (s subnet) importSuffix() string {
	cidr := strings.NewReplacer(".", "-", "/", "-").Replace(s.CidrBlock)
	return fmt.Sprintf("%s-%s-%s", s.AvailabilityZone, cidr, s.Type)
}

func (s subnet) importName() string { return "subnet-" + s.importSuffix() }

type securityGroupRule struct {
	fromPort, toPort    int
	protocol, direction string
	cidrs               []string
}

// externalName is Terraform's id of an aws_security_group_rule: a hash of what
// the rule says, which no AWS API returns. A wrong hash still imports the rule,
// because Terraform matches it by its spec. But without a name Crossplane creates
// the rule again and AWS refuses the duplicate.
//
// The checksum is unsigned. Terraform's code reads as if it wrapped to a signed
// int, but Go's int has 64 bits here, and live rules have ids above 2^31.
func (r securityGroupRule) externalName(groupID string) string {
	parts := []string{groupID}
	for _, port := range []int{r.fromPort, r.toPort} {
		if port > 0 {
			parts = append(parts, fmt.Sprint(port))
		}
	}
	parts = append(parts, r.protocol, r.direction)
	parts = append(parts, slices.Sorted(slices.Values(r.cidrs))...)
	signature := strings.Join(parts, "-") + "-"
	return fmt.Sprintf("sgrule-%d", crc32.ChecksumIEEE([]byte(signature)))
}

// networkExternalNames are the external names that the Network gets. A subnet
// that it doesn't compose is left out: one that an earlier layout left behind is
// normal, because Provision and ObserveOnly never delete, and its name would
// abort the whole Network.
func (in *input) networkExternalNames() map[string]string {
	valid := slices.Clone(networkImportNames)
	for _, s := range in.subnets {
		valid = append(valid, s.importName(), "rta-"+s.importSuffix())
	}
	return in.handedOnNames(keyNetwork, valid)
}

func (in *input) clusterExternalNames() map[string]string {
	return in.handedOnNames(keyCluster, clusterImportNames)
}

// handedOnNames are the external names for the resources of the Network or the
// EKS. Without an import these are the ones it got the last time: a key that is
// left out is deleted from its spec, and it would stop setting that external
// name. With an import the discovery alone decides. What was handed on isn't
// what the resource has now, and a dead identifier that the provider has since
// replaced would be set again for good.
func (in *input) handedOnNames(key resource.Name, valid []string) map[string]string {
	names := in.discoveredNames
	if names == nil && in.exists(key) {
		// An absent field leaves names nil.
		_ = in.observed[key].Resource.GetValueInto("spec.parameters.externalNames", &names)
	}
	out := map[string]string{}
	for name, externalName := range names {
		if slices.Contains(valid, name) {
			out[name] = externalName
		}
	}
	return out
}

// externalNames is a decorator that sets the external names of the resources
// that can be imported. The one that a resource has goes before a discovered one,
// which could point it at another AWS resource. It is also set without an
// import: Crossplane applies resources server-side, so once this function has set
// the annotation, leaving it out deletes it.
func externalNames(in *input, desired map[resource.Name]*resource.DesiredComposed, _ []usageEdge) error {
	for key, r := range desired {
		if !importable(key) {
			continue
		}
		name := in.discoveredNames[string(key)]
		if in.exists(key) {
			name = cmp.Or(in.observed[key].Resource.GetAnnotations()[externalNameAnnotation], name)
		}
		if name == "" {
			continue
		}
		annotations := r.Resource.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[externalNameAnnotation] = name
		r.Resource.SetAnnotations(annotations)
	}
	return nil
}
