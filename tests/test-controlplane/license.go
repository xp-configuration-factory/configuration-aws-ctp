package main

import (
	"fmt"
	"slices"
)

// sharedSecret is the license Secret that several ControlPlanes name.
var sharedSecret = licenseSecret("uxp-license-shared")

func licenseSecret(name string) obj { return obj{"name": name, "namespace": "crossplane-system"} }

func license(secret obj) obj { return obj{"license": obj{"secretRef": secret}} }

func created(name, namespace, at string) obj {
	return obj{"name": name, "namespace": namespace, "creationTimestamp": at}
}

// sharing is a ControlPlane that names the shared Secret, as the function finds it among all ControlPlanes. Its id is
// its name.
func sharing(metadata obj) obj {
	return controlPlane(metadata, merge(obj{"id": metadata["name"]}, license(sharedSecret)))
}

// sharingXR is the XR that is rendered, naming the shared Secret.
func sharingXR(metadata obj) obj { return xrAs(metadata, license(sharedSecret)) }

// holding adds that the ControlPlane has the license of this Secret installed.
func holding(secret, cp obj) obj { return merge(cp, status(license(secret))) }

// conflict is the condition of an XR whose Secret is claimed by another one, "<namespace>/<name>".
func conflict(claimedBy string) obj {
	return obj{
		"type":   "LicenseConflict",
		"status": "True",
		"reason": "DuplicateSecret",
		"message": fmt.Sprintf("License secret is already claimed by ControlPlane '%s'. "+
			"Each ControlPlane must use a unique license secret.", claimedBy),
	}
}

// composesNoLicense is the smallest set of resources, which has neither the Secret nor the License.
func composesNoLicense() obj {
	refs := make(list, 0, len(smallest))
	for _, r := range resourceRefs(smallest) {
		full := r.(obj)
		refs = append(refs, obj{"kind": full["kind"], "name": full["name"]})
	}
	return composes(refs)
}

// observedLicense is the Secret and the License installed in the cluster from a Secret of this name.
func observedLicense(secret string) list {
	inPlatform := func(name, key string) obj {
		return obj{"name": name, "namespace": "platform", "annotations": obj{resourceName: key}}
	}
	return list{
		observedAs(objectType, inPlatform("test-cp-uxp-license-secret", "uxp-license-secret"), obj{
			"spec": merge(
				manifest(obj{
					"apiVersion": "v1",
					"kind":       "Secret",
					"metadata":   licenseSecret(secret),
					"type":       "Opaque",
				}),
				copiedFrom(secret),
			),
		}),
		observedAs(objectType, inPlatform("test-cp-uxp-license", "uxp-license"), obj{
			"spec": manifest(obj{
				"apiVersion": "licensing.upbound.io/v1alpha1",
				"kind":       "License",
				"metadata":   obj{"name": "uxp"},
				"spec":       obj{"secretRef": licenseSecret(secret)},
			}),
			"status": obj{"conditions": list{isReady()}},
		}),
	}
}

// copiedFrom is how the Object of the Secret gets its data.
func copiedFrom(secret string) obj {
	return obj{"references": list{obj{
		"patchesFrom": merge(
			obj{"apiVersion": "v1", "kind": "Secret", "fieldPath": `data["license.json"]`},
			licenseSecret(secret),
		),
		"toFieldPath": `data["license.json"]`,
	}}}
}

// keepsLicense expects the Secret and the License still to be those of this Secret.
func keepsLicense(secret string) list {
	return list{
		expect(objectType, "test-cp-uxp-license-secret", merge(
			manifest(obj{"metadata": obj{"name": secret}}),
			copiedFrom(secret),
		)),
		expect(objectType, "test-cp-uxp-license", manifest(obj{"spec": obj{"secretRef": obj{"name": secret}}})),
	}
}

func licenseCases() []testCase {
	getsLicense := list{
		exists(objectType, "test-cp-uxp-license-secret"),
		exists(objectType, "test-cp-uxp-license"),
	}
	return []testCase{
		{
			name: "license-targets-crossplane-system",
			xr:   xr(merge(obj{"backup": backupOn}, license(obj{"name": "uxp-license-test-cp"}))),
			expected: list{
				expect(objectType, "test-cp-uxp-license-secret", merge(
					manifest(obj{"kind": "Secret", "metadata": licenseSecret("uxp-license-test-cp")}),
					// The XRD's default: the XR names no namespace.
					obj{"references": list{obj{
						"patchesFrom": obj{"name": "uxp-license-test-cp", "namespace": "default"},
					}}},
				)),
				expectXR(status(license(obj{"name": "uxp-license-test-cp", "namespace": "default"}))),
				expect(objectType, "test-cp-uxp-license", manifest(obj{
					"kind": "License",
					"spec": obj{"secretRef": licenseSecret("uxp-license-test-cp")},
				})),
			},
		},

		// A license may not be used by two UXP clusters. Of the ControlPlanes that share a license Secret only the
		// oldest keeps it, so a newcomer never strips a live one. The XR's name differs from its id, which also pins
		// that an XR recognizes itself by namespace and name, and that the Objects are named after the id.
		{
			name: "license-shared-secret-oldest-keeps-license",
			xr:   sharingXR(created("test-cp-xr", "platform", "2026-01-01T00:00:00Z")),
			extra: list{
				controlPlane(created("test-cp-xr", "platform", "2026-01-01T00:00:00Z"),
					merge(obj{"id": "test-cp"}, license(sharedSecret))),
				sharing(created("newer-cp", "platform", "2026-02-01T00:00:00Z")),
			},
			expected: getsLicense,
		},

		// XRs of the same name in different namespaces are different ControlPlanes.
		{
			name: "license-shared-secret-conflict-across-namespaces",
			xr:   sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
				sharing(created("test-cp", "team-b", "2026-01-01T00:00:00Z")),
			},
			expected: list{
				expectXR(merge(composesNoLicense(), conditions(obj{"type": "Ready"}, conflict("team-b/test-cp")))),
			},
		},

		// Equal creationTimestamps (e.g. from one GitOps apply): namespace and name decide, so exactly one of the two
		// keeps the license.
		{
			name: "license-shared-secret-same-timestamp-tie-break",
			xr:   sharingXR(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
				sharing(created("other-cp", "platform", "2026-01-01T00:00:00Z")),
			},
			expected: list{expectXR(conditions(obj{"type": "Ready"}, conflict("platform/other-cp")))},
		},

		// A holder (status.controlplane.license) outranks an older XR that is none, so a reset creationTimestamp or a
		// tie within one second never hands a held license to a second XR.
		{
			name:  "license-shared-secret-holder-outranks-older",
			xr:    sharingXR(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
			extra: list{holding(sharedSecret, sharing(created("newer-cp", "platform", "2026-02-01T00:00:00Z")))},
			expected: list{
				expectXR(merge(composesNoLicense(), conditions(obj{"type": "Ready"}, conflict("platform/newer-cp")))),
			},
		},

		// A race within one second: the holder keeps the license and reports no conflict, although a peer that was
		// created in the same second, with nothing installed, sorts before it by name.
		{
			name:  "license-shared-secret-holder-wins-tie",
			xr:    holding(sharedSecret, sharingXR(created("test-cp", "platform", "2026-01-01T00:00:00Z"))),
			extra: list{sharing(created("other-cp", "platform", "2026-01-01T00:00:00Z"))},
			expected: append(slices.Clone(getsLicense), expectXR(status(merge(
				license(sharedSecret),
				obj{"conditions": list{obj{"type": "Ready"}}},
			)))),
		},

		// A holder keeps its claim after its spec moves to another Secret (on a conflict there it keeps the installed
		// license), so an older XR that is pointed at the held Secret is refused.
		{
			name: "license-held-secret-claimed-after-holder-repointed",
			xr:   sharingXR(created("test-cp", "platform", "2026-01-01T00:00:00Z")),
			extra: list{
				holding(sharedSecret, controlPlane(created("newer-cp", "platform", "2026-02-01T00:00:00Z"),
					merge(obj{"id": "newer-cp"}, license(licenseSecret("uxp-license-other"))))),
			},
			expected: list{
				expectXR(merge(composesNoLicense(), conditions(obj{"type": "Ready"}, conflict("platform/newer-cp")))),
			},
		},

		// With three that share, the message names the oldest, the one that holds the license, not whichever older
		// peer is listed first.
		{
			name: "license-shared-secret-three-sharers-names-oldest",
			xr:   sharingXR(created("test-cp", "platform", "2026-03-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-03-01T00:00:00Z")),
				sharing(created("mid-cp", "platform", "2026-02-01T00:00:00Z")),
				sharing(created("old-cp", "platform", "2026-01-01T00:00:00Z")),
			},
			expected: list{expectXR(conditions(obj{"type": "Ready"}, conflict("platform/old-cp")))},
		},

		// A ControlPlane that is being deleted holds no claim, so its replacement installs the license without waiting
		// for the older one's teardown.
		{
			name: "license-shared-secret-terminating-peer-holds-no-claim",
			xr:   sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra: list{
				sharing(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
				sharing(merge(
					created("older-cp", "platform", "2026-01-01T00:00:00Z"),
					obj{"deletionTimestamp": "2026-03-01T00:00:00Z"},
				)),
			},
			expected: getsLicense,
		},

		// On a conflict an XR keeps a license that it already has installed, so the guard never deletes a live License
		// (e.g. of ControlPlanes that shared a Secret before there was a guard). The XR itself isn't among the extra
		// resources: with a copy of it there, the render drops the observed resources.
		{
			name:     "license-conflict-keeps-installed-license",
			xr:       sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra:    list{sharing(created("older-cp", "platform", "2026-01-01T00:00:00Z"))},
			observed: observedLicense("uxp-license-shared"),
			expected: append(keepsLicense("uxp-license-shared"), expectXR(conditions(
				obj{"type": "Ready"},
				obj{"type": "LicenseConflict", "status": "True", "reason": "DuplicateSecret"},
			))),
		},

		// An XR with a conflict stays on the Secret that its license was installed from, so pointing it at a claimed
		// Secret neither removes nor swaps the live License.
		{
			name:     "license-conflict-keeps-installed-secret-not-new-spec",
			xr:       sharingXR(created("test-cp", "platform", "2026-02-01T00:00:00Z")),
			extra:    list{sharing(created("older-cp", "platform", "2026-01-01T00:00:00Z"))},
			observed: observedLicense("uxp-license-test-cp"),
			expected: append(keepsLicense("uxp-license-test-cp"), expectXR(status(merge(
				license(licenseSecret("uxp-license-test-cp")),
				obj{"conditions": list{
					obj{"type": "Ready"},
					obj{"type": "LicenseConflict", "status": "True", "reason": "DuplicateSecret"},
				}},
			)))),
		},
	}
}
