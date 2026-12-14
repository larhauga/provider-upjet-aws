// SPDX-FileCopyrightText: 2024 The Crossplane Authors <https://crossplane.io>
//
// SPDX-License-Identifier: Apache-2.0

package clients

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/crossplane/upjet/v2/pkg/terraform"
	"github.com/hashicorp/terraform-provider-aws/xpprovider"
	"k8s.io/utils/ptr"

	pcv1beta1 "github.com/upbound/provider-aws/v2/apis/namespaced/v1beta1"
)

// Every reconcile builds a new TF AWS client; they must share connections.
func TestNoForkAWSClientReusesConnections(t *testing.T) {
	isolateAWSEnv(t)
	unsetEnv(t, "AWS_CA_BUNDLE")
	ctx := context.Background()
	_, provider, err := xpprovider.GetProvider(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<DescribeVpcsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><vpcSet/></DescribeVpcsResponse>`))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	pc := &pcv1beta1.ClusterProviderConfig{Spec: pcv1beta1.ProviderConfigSpec{
		SkipReqAccountId:     true,
		SkipMetadataApiCheck: true,
		Endpoint:             &pcv1beta1.EndpointConfig{Services: []string{"ec2"}, URL: pcv1beta1.URLConfig{Static: ptr.To(srv.URL)}},
	}}
	config := &SetupConfig{TerraformProvider: provider}
	var clients []aws.HTTPClient
	for range 3 {
		ps := terraform.Setup{ClientMetadata: map[string]string{keyAccountID: "123456789012"}}
		if err := configureNoForkAWSClient(ctx, &ps, config, "us-east-1", aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, pc, ""); err != nil {
			t.Fatal(err)
		}
		meta := ps.Meta.(*xpprovider.AWSClient)
		if _, err := meta.EC2Client(ctx).DescribeVpcs(ctx, &ec2.DescribeVpcsInput{}); err != nil {
			t.Fatal(err)
		}
		clients = append(clients, meta.AwsConfig(ctx).HTTPClient)
	}
	if clients[0] != clients[1] || clients[1] != clients[2] {
		t.Error("each client setup got its own HTTP client")
	}
	if got := conns.Load(); got != 1 {
		t.Errorf("want 1 connection for 3 client setups, got %d", got)
	}
}
