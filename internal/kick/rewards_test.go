package kick

import (
	"context"
	"errors"
	"streampoint.farmer/internal/rewards"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRewardHelperHandshake(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker")
	script := `#!/usr/bin/python3
import sys,json
request=json.loads(sys.stdin.readline())
def emit(v): print(json.dumps(v),flush=True)
assert len(sys.argv)==1
assert request['token']=='fixture-private'
q={'channel':'stream','channel_id':'99','user_id':'1','balance':1000,'verified_at':1,'reward':request.get('reward',{})}
if request['action']=='reward-read':
 emit({'type':'reward-quote','quote':q})
else:
 emit({'type':'reward-ready','quote':q})
 auth=json.loads(sys.stdin.readline())
 assert auth['action']=='authorize' and auth['transactionId']==request['transactionId']
 emit({'type':'reward-result','state':'accepted','message':'fixture'})
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := rewardClient{manager: &Manager{binary: path}, account: &account{credentials: credentials{ID: "1", Login: "fixture", Token: "fixture-private"}}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q, err := c.Read(ctx, "stream")
	if err != nil || q.ChannelID != "99" {
		t.Fatal(q, err)
	}
	q.Reward = rewards.Reward{ID: "xp", Cost: 200, Type: "xp", Available: true}
	called := false
	result := c.Redeem(ctx, q, "durable-id", func(fresh rewards.Quote) error {
		called = true
		if fresh.ChannelID != "99" {
			return errors.New("identity")
		}
		return nil
	})
	if !called || result.State != "accepted" {
		t.Fatal("handshake failed", result)
	}
	result = c.Redeem(ctx, q, "not-authorized", func(rewards.Quote) error { return errors.New("policy changed") })
	if result.State == "accepted" {
		t.Fatal("sent without authorization")
	}
}
