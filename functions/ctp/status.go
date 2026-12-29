package main

import (
	"fmt"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

// statusOf is the XR's status by field path. status.controlplane.license is
// read by licenseHolder on the other ControlPlanes, and status.controlplane.k8gb
// by whoever delegates the zone.
func statusOf(in *input) (map[string]any, error) {
	status := awsv1alpha1.ControlPlaneStatusControlplane{
		Uxp:        &awsv1alpha1.ControlPlaneStatusControlplaneUxp{Version: ptr.To(in.uxpVersion), Ready: ptr.To(in.deployed[keyUXPRelease])},
		Backup:     backupStatus(in),
		Resources:  resourcesStatus(in),
		Nodes:      &awsv1alpha1.ControlPlaneStatusControlplaneNodes{InstanceType: ptr.To(ptr.Deref(in.nodes.InstanceType, ""))},
		K8Gb:       k8gbStatus(in),
		Conditions: conditions(in),
	}
	if in.created != "" {
		status.Created = ptr.To(in.created)
	}
	if in.runningInstanceType != "" {
		status.Nodes.CurrentInstanceType = ptr.To(in.runningInstanceType)
	}
	if l := in.installedLicense; l != nil {
		status.License = &awsv1alpha1.ControlPlaneStatusControlplaneLicense{
			SecretRef: &awsv1alpha1.ControlPlaneStatusControlplaneLicenseSecretRef{Name: ptr.To(l.name), Namespace: ptr.To(l.namespace)},
		}
	}
	if in.vpa.mentioned {
		status.ProviderVerticalPodAutoscaling = &awsv1alpha1.ControlPlaneStatusControlplaneProviderVerticalPodAutoscaling{
			Enabled: ptr.To(yesOrNo(in.vpa.enabled)),
		}
	}
	if in.knative.mentioned {
		status.Knative = &awsv1alpha1.ControlPlaneStatusControlplaneKnative{Enabled: ptr.To(yesOrNo(in.knative.enabled))}
	}

	var fields map[string]any
	if err := convertViaJSON(&fields, status); err != nil {
		return nil, errors.Wrap(err, "cannot convert status")
	}
	out := map[string]any{}
	for name, value := range fields {
		out["status.controlplane."+name] = value
	}
	return out, nil
}

func backupStatus(in *input) *awsv1alpha1.ControlPlaneStatusControlplaneBackup {
	if !in.backup.enabled {
		return nil
	}
	s := &awsv1alpha1.ControlPlaneStatusControlplaneBackup{Enabled: ptr.To("yes")}
	if in.backup.bucket != "" {
		s.BucketArn = ptr.To(bucketARN(in.backup.bucket))
	}
	if in.backupRoleARN != "" {
		s.RoleArn = ptr.To(in.backupRoleARN)
	}
	// UXP's field is lastBackup, without "Time".
	if last := in.observedString(keyBackupSchedule, "status.atProvider.manifest.status.lastBackup"); last != "" {
		s.LastBackupTime = ptr.To(last)
	}
	return s
}

// resourcesStatus counts everything that is composed, the Usages included.
func resourcesStatus(in *input) *awsv1alpha1.ControlPlaneStatusControlplaneResources {
	var synced, ready, both int
	for name, o := range in.observed {
		isSynced := hasTrueCondition(o.Resource.Object, "status.conditions", "Synced")
		if isSynced {
			synced++
		}
		if in.ready[name] {
			ready++
		}
		if isSynced && in.ready[name] {
			both++
		}
	}
	return &awsv1alpha1.ControlPlaneStatusControlplaneResources{
		Total: ptr.To(len(in.observed)), Synced: &synced, Ready: &ready, SyncedAndReady: &both,
	}
}

func k8gbStatus(in *input) *awsv1alpha1.ControlPlaneStatusControlplaneK8Gb {
	if !in.k8gb.mentioned {
		return nil
	}
	s := &awsv1alpha1.ControlPlaneStatusControlplaneK8Gb{Enabled: ptr.To(yesOrNo(in.k8gb.enabled))}
	if !in.k8gb.enabled {
		return s
	}
	// The name server's name as k8gb itself builds it: the geo tag before the
	// zone, relative to its parent and with dashes for dots.
	zone := strings.ReplaceAll(strings.TrimSuffix(in.k8gb.dnsZone, "."+in.k8gb.parentZone), ".", "-")
	nameServer := fmt.Sprintf("gslb-ns-%s-%s.%s", in.k8gb.geoTag, zone, in.k8gb.parentZone)
	s.NsName = ptr.To(nameServer)
	if in.coreDNSEndpoint != "" {
		s.CoreDNSEndpoint = ptr.To(in.coreDNSEndpoint)
	}
	if in.hasK8gbEIPs() {
		var addresses []string
		records := []string{fmt.Sprintf("%s. NS %s.", in.k8gb.dnsZone, nameServer)}
		for _, ip := range in.k8gbEIPs {
			addresses = append(addresses, ip.publicIP)
			records = append(records, fmt.Sprintf("%s. A %s", nameServer, ip.publicIP))
		}
		s.GlueAddresses = &addresses
		s.DelegationRecord = ptr.To(strings.Join(records, "\n"))
	}
	return s
}

// conditions are the function's own, for people to read. Crossplane has its own
// condition Ready at status.conditions.
func conditions(in *input) *[]awsv1alpha1.ControlPlaneStatusControlplaneConditionsItem {
	resources := resourcesStatus(in)
	var out []awsv1alpha1.ControlPlaneStatusControlplaneConditionsItem
	add := func(conditionType, status, reason, message string) {
		out = append(out, awsv1alpha1.ControlPlaneStatusControlplaneConditionsItem{
			Type: &conditionType, Status: &status, Reason: &reason, Message: &message,
		})
	}

	if total, ready := *resources.Total, *resources.SyncedAndReady; total > 0 && ready == total {
		add("Ready", "True", "Available", "Control plane is ready")
	} else {
		add("Ready", "False", "Creating", fmt.Sprintf("Waiting for resources: %d/%d ready", ready, total))
	}
	if running, wanted := in.runningInstanceType, ptr.Deref(in.nodes.InstanceType, ""); running != "" && running != wanted {
		add("NodeGroupTypeImmutable", "True", "ImmutableField", fmt.Sprintf(
			"NodeGroup instanceType is immutable. Current: %s, Desired: %s. To change instance type, provision a new "+
				"ControlPlane with backup.installFrom pointing to this control plane's backup.", running, wanted))
	}
	if in.licenseHolder != "" {
		add("LicenseConflict", "True", "DuplicateSecret", fmt.Sprintf(
			"License secret is already claimed by ControlPlane '%s'. Each ControlPlane must use a unique license secret.", in.licenseHolder))
	}
	if in.backup.enabled && !in.backup.located {
		message := "Backup is on, but spec.parameters.backup.location is missing or isn't the ARN of an S3 bucket"
		if in.backup.bucket != "" {
			arn := bucketARN(in.backup.bucket)
			message += fmt.Sprintf(". What is composed of the backup stays and uses the bucket %s, but a part that is missing "+
				"isn't composed. Set the location to %s to keep this bucket.", arn, arn)
		} else {
			message += ", so nothing is backed up. Set it to the ARN of the bucket for the backups."
		}
		add("BackupLocationMissing", "True", "MissingField", message)
	}
	if in.k8gb.enabled && in.publicSubnets() == 0 {
		add("K8gbInstall", "False", "NoPublicSubnet", "k8gb is enabled but the network has no public subnet, so the "+
			"CoreDNS NLB and k8gb cannot be provisioned. Provide at least one public subnet.")
	} else if in.k8gb.enabled && !in.hasK8gbEIPs() && !in.exists(keyK8gbRelease) {
		add("K8gbInstall", "False", "WaitingForEIPs", fmt.Sprintf(
			"Waiting for CoreDNS Elastic IPs: %d/%d allocated. k8gb install is held until all are ready.", len(in.k8gbEIPs), in.publicSubnets()))
	}
	return &out
}
