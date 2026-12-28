package main

import (
	_ "embed"
	"fmt"
	"strings"
)

// The IAM documents. Each has to stay the same string, byte for byte: another
// string that means the same is an update of every existing role and policy. So
// they are text and don't go through encoding/json, which would write no spaces
// and sort the keys.

// podIdentityTrustPolicy lets EKS Pod Identity assume a role.
const podIdentityTrustPolicy = `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
	`"Principal": {"Service": "pods.eks.amazonaws.com"}, "Action": ["sts:AssumeRole", "sts:TagSession"]}]}`

// lbControllerPolicyFile is the policy that the AWS Load Balancer Controller
// publishes for v2.17.1, the version of the chart in charts.go:
// docs/install/iam_policy.json at that tag. A newer controller needs more
// actions, so the two change together.
//
//go:embed lb-controller-policy.json
var lbControllerPolicyFile string

// oneLine joins the lines of an indented JSON document, with one space after
// each comma and each colon.
func oneLine(document string) string {
	var b strings.Builder
	for line := range strings.Lines(document) {
		line = strings.TrimSpace(line)
		b.WriteString(line)
		if strings.HasSuffix(line, ",") {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// serviceAccountTrustPolicy lets one service account of the cluster assume a
// role through the cluster's OIDC provider.
func serviceAccountTrustPolicy(oidcProviderARN, oidcHost, namespace, serviceAccount string) string {
	return fmt.Sprintf(`{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", "Principal": {"Federated": %q}, `+
		`"Action": "sts:AssumeRoleWithWebIdentity", "Condition": {"StringEquals": {%q: %q}}}]}`,
		oidcProviderARN, oidcHost+":sub", "system:serviceaccount:"+namespace+":"+serviceAccount)
}

// bucketPolicy lets a role read and write the objects of one bucket, and only
// read those of source, unless that is empty.
func bucketPolicy(bucket, source string) string {
	statements := bucketStatement(bucket, `"s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"`)
	if source != "" {
		// The region of this bucket isn't known: see backupConfig.
		statements += ", " + bucketStatement(source, `"s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"`)
	}
	return `{"Version": "2012-10-17", "Statement": [` + statements + `]}`
}

func bucketStatement(bucket, actions string) string {
	arn := "arn:aws:s3:::" + bucket
	return fmt.Sprintf(`{"Effect": "Allow", "Action": [%s], "Resource": [%q, %q]}`, actions, arn, arn+"/*")
}
