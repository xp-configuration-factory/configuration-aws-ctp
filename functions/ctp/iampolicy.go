package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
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

// bucketPolicy lets a role read and write the objects of bucket, and only read
// those of source. Either can be empty, but not both.
func bucketPolicy(bucket, source string) string {
	var statements []string
	if bucket != "" {
		statements = append(statements, bucketStatement(bucket, `"s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"`))
	}
	if source != "" {
		// The region of this bucket isn't known: see backupConfig.
		statements = append(statements, bucketStatement(source, `"s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"`))
	}
	return `{"Version": "2012-10-17", "Statement": [` + strings.Join(statements, ", ") + `]}`
}

// writableBucket is the bucket that a document of bucketPolicy lets the role
// write to, or empty.
func writableBucket(document string) string {
	var policy struct {
		Statement []struct{ Action, Resource []string }
	}
	if err := json.Unmarshal([]byte(document), &policy); err != nil {
		return ""
	}
	for _, s := range policy.Statement {
		if slices.Contains(s.Action, "s3:PutObject") && len(s.Resource) > 0 {
			return bucketName(s.Resource[0])
		}
	}
	return ""
}

func bucketStatement(bucket, actions string) string {
	arn := bucketARN(bucket)
	return fmt.Sprintf(`{"Effect": "Allow", "Action": [%s], "Resource": [%q, %q]}`, actions, arn, arn+"/*")
}
