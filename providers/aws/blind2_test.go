package aws

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"preflight/core"
)

// secondKeyWasWrong is keyWasWrong for the second blind set. Its author read only the page about each service's direct
// targets, and AWS documents these ways on another one.
var secondKeyWasWrong = map[string]struct{ url, says string }{
	"Q68": {"https://docs.aws.amazon.com/AmazonS3/latest/userguide/EventBridge.html", "You can use EventBridge rules to route events to additional targets."},
	"Q69": {"https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-custom-bus-universal-targets.html", "For example, `arn:aws:events:::aws-sdk:dynamodb:putItem` invokes DynamoDB `PutItem`"},
	"Q73": {"https://docs.aws.amazon.com/AmazonS3/latest/userguide/MultiRegionAccessPoints.html", "uses AWS Global Accelerator to automatically route over the AWS global network to the closest proximity S3 bucket"},
	"Q80": {"https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/eventbridge-for-dynamodb.html", "An EventBridge pipe consumes events from DynamoDB Streams and routes them to a target"},
	"Q82": {"https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-pipes-kinesis.html", "You can use EventBridge Pipes to receive records in a Kinesis data stream."},
	"Q88": {"https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/rds-cloud-watch-events.html", "You can set a variety of targets, such as an AWS Lambda function or an Amazon SNS topic, which receive events in JSON format."},
}

// TestSecondBlindKey asks every row of the second key. A warning about a connection AWS documents fails, and so does
// "possible" for one it does not. An answer that checks nothing is listed, so that a new one is noticed. The score to
// quote is the raw one in testdata/blind2/README.md, not this.
func TestSecondBlindKey(t *testing.T) {
	raw, err := os.ReadFile("testdata/blind2/connections.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []blindRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	cat := core.NewServiceCatalogue(loadServices(t).AsWritten)
	var unchecked []string
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.ID] = true
		q := core.ConnectionQuestion{Source: core.ConnectionEnd{ServiceID: r.From, Settings: r.FromSettings},
			Target: core.ConnectionEnd{ServiceID: r.To, Settings: r.ToSettings}, Edge: core.EdgeTypeRoutesTo}
		if r.Purpose != nil {
			q.Purpose = *r.Purpose
		}
		_, wrongRow := secondKeyWasWrong[r.ID]
		documented := r.Label == "possible" || wrongRow
		switch got := core.CheckConnection(cat, q); got.Verdict {
		case core.ConnectionPossible:
			if !documented {
				t.Errorf("%s: missed. %s -> %s: got possible: %s", r.ID, r.From, r.To, got.Reason)
			}
		case core.ConnectionNoDocumentedPath, core.ConnectionNotSupported:
			if documented {
				t.Errorf("%s: false warning. %s -> %s: got %s: %s\nAWS documents it: %s\n%s", r.ID, r.From, r.To, got.Verdict, got.Reason, r.Quote, r.URL)
			}
		default:
			if documented {
				unchecked = append(unchecked, r.ID)
			}
		}
	}
	if got := strings.Join(unchecked, " "); got != secondKeyNotCheckable {
		t.Errorf("documented, and not checkable: %s\nwant: %s", got, secondKeyNotCheckable)
	}
	for id, w := range secondKeyWasWrong {
		if !seen[id] || w.says == "" || !strings.HasPrefix(w.url, "https://docs.aws.amazon.com/") {
			t.Errorf("%s: name a row of the key, the AWS page that proves it wrong, and what the page says", id)
		}
	}
}

// The documented rows Preflight still cannot check. Q06, Q13 and Q51 depend on a setting the row does not state.
// Q55 and Q56 were here until Lex and Textract had a record, and Q44 until the VPC had one for its flow logs.
const secondKeyNotCheckable = "Q06 Q13 Q22 Q51"
