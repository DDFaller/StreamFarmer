package twitch

import (
	"context"
	"encoding/json"
	"streampoint.farmer/internal/rewards"
	"io"
	"net/http"
	"strings"
	"testing"
)

type rewardTransport func(*http.Request) (*http.Response, error)

func (f rewardTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRewardWritesAreSingleSendAndPolicyGated(t *testing.T) {
	writes := 0
	writeBody := `{"error":"temporary"}`
	writeStatus := 500
	g := &GQLClient{authToken: "fixture", httpClient: &http.Client{Transport: rewardTransport(func(request *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(request.Body)
		var payload struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			t.Fatal(err)
		}
		stack := []rune{}
		for _, r := range payload.Query {
			switch r {
			case '{', '(':
				stack = append(stack, r)
			case '}', ')':
				if len(stack) == 0 || (r == '}' && stack[len(stack)-1] != '{') || (r == ')' && stack[len(stack)-1] != '(') {
					t.Fatal("malformed GraphQL query")
				}
				stack = stack[:len(stack)-1]
			}
		}
		if len(stack) != 0 {
			t.Fatal("incomplete GraphQL query")
		}

		body := `{"data":{"currentUser":{"id":"1"},"channel":{"id":"99","self":{"communityPoints":{"balance":1000,"userRedemptions":[]}},"communityPointsSettings":{"customRewards":[{"id":"reward","title":"Bônus +15% XP PokeIdle","prompt":"1 hora de XP no PokeIdle","cost":200,"isEnabled":true,"isPaused":false,"isInStock":true,"isUserInputRequired":false,"isSubOnly":false,"pricingType":"POINTS"}]}}}}`
		status := 200
		if strings.Contains(string(data), "mutation ") {
			writes++
			body = writeBody
			status = writeStatus
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}}
	q, err := g.Read(context.Background(), "stream")
	if err != nil {
		t.Fatal(err)
	}
	q.Reward = q.Rewards[0]
	authorized := 0
	result := g.Redeem(context.Background(), q, "transaction", func(fresh rewards.Quote) error { authorized++; return nil })
	if result.State != "uncertain" || writes != 1 || authorized != 1 {
		t.Fatal("ambiguous write retried", result, writes)
	}
	writeBody = `{"data":{"redeemCommunityPointsCustomReward":{"redemption":null,"error":null}}}`
	writeStatus = 200
	result = g.Redeem(context.Background(), q, "missing-receipt", func(rewards.Quote) error { return nil })
	if result.State != "uncertain" || writes != 2 {
		t.Fatal("missing receipt accepted", result)
	}
	q.Reward.Cost = 300
	result = g.Redeem(context.Background(), q, "other", func(rewards.Quote) error { t.Fatal("changed price authorized"); return nil })
	if result.State != "rejected" || writes != 2 {
		t.Fatal("changed price spent points")
	}
}

func TestCatalogueDiagnosticsDoNotExposePlatformText(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"errors":[{"message":"unexpected token EOF secret-fixture"}]}`, "syntax error"},
		{`{"errors":[{"message":"Cannot query field secret-fixture"}]}`, "schema changed"},
		{`{"errors":[{"message":"arbitrary secret-fixture"}]}`, "rejected catalogue query"},
		{`not JSON secret-fixture`, "Malformed"},
	} {
		g := &GQLClient{httpClient: &http.Client{Transport: rewardTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}}
		_, err := g.Read(context.Background(), "stream")
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret-fixture") {
			t.Fatal("unsafe or missing diagnostic", err)
		}
	}
}
