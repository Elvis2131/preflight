package traffic

import (
	"context"
	"time"
)

// What arrives in a Kinesis stream is counted, by reading it. A record that no recorded call brought came from the one part that is drawn
// into the stream and has no code of the person. With two of those, or with code whose calls are not seen, nobody knows, and nothing is
// said. The same is not possible for a queue without taking its messages.

// stream is one stream of which it can be told where records come from.
type stream struct {
	node, name string
	from       string // the part that they come from
	// Code of the person writes to it too. Its call is noted when it is over, which can be after its records were counted, so what is
	// counted at one look is told at the next.
	shared bool

	shards map[string]string // to the place where the next look begins; nil before the first look
	looked time.Time

	arrived, counted int // records, now and at the look before
	brought          int // by calls that were recorded
	told             int // that went over the arrow
}

// planStreams finds the streams of which it can be told. What runs is known by now.
func (w *Watch) planStreams() {
	clear(w.streams)
	for node, name := range w.cfg.Streams {
		s := &stream{node: node, name: name}
		certain := name != ""
		for a := range w.drawn {
			switch {
			case a.to != node:
			case w.linked[a.from]:
				s.shared = true
				certain = certain && w.run.Covered[a.from]
			case w.silent[a.from]:
			case s.from != "":
				certain = false
			default:
				s.from = a.from
			}
		}
		if certain && s.from != "" {
			w.streams[node] = s
		}
	}
}

const (
	recordsAtOnce = 1000
	pagesAtOnce   = 10
)

// lookAtStream counts what arrived since the last look.
func (w *Watch) lookAtStream(ctx context.Context, s *stream) {
	now := time.Now()
	if s.shards == nil || now.Sub(s.looked) > lookBack {
		w.beginStream(ctx, s, now)
		return
	}
	n := 0
	for id, at := range s.shards {
		for range pagesAtOnce {
			var page struct {
				Records           []struct{} // only counted
				NextShardIterator string
			}
			if err := w.ask(ctx, "kinesis", "Kinesis_20131202.GetRecords", map[string]any{"ShardIterator": at, "Limit": recordsAtOnce}, &page); err != nil {
				s.shards = nil // from the newest record again
				break
			}
			n += len(page.Records)
			if at = page.NextShardIterator; at == "" { // "If the shard has been closed ... GetRecords returns null in NextShardIterator."
				s.shards = nil
				break
			}
			s.shards[id] = at
			if len(page.Records) < recordsAtOnce {
				break
			}
		}
		if s.shards == nil {
			break
		}
	}
	s.looked = now
	w.mu.Lock()
	defer w.mu.Unlock()
	s.arrived += n
	sure := s.arrived
	if s.shared || s.brought > 0 {
		sure = s.counted
	}
	s.counted = s.arrived
	if more := sure - s.brought - s.told; more > 0 {
		s.told += more
		w.move(Move{From: s.from, To: s.node, Calls: more, Items: more}, "Record")
	}
}

// beginStream finds the end of the stream. "LATEST - Start reading just after the most recent record in the shard, so that you always
// read the most recent data in the shard."
func (w *Watch) beginStream(ctx context.Context, s *stream, now time.Time) {
	w.mu.Lock()
	s.arrived, s.counted, s.brought, s.told = 0, 0, 0, 0
	w.mu.Unlock()
	s.shards, s.looked = nil, now
	var list struct{ Shards []struct{ ShardId string } }
	if w.ask(ctx, "kinesis", "Kinesis_20131202.ListShards", map[string]any{"StreamName": s.name}, &list) != nil {
		return
	}
	shards := map[string]string{}
	for _, shard := range list.Shards {
		var at struct{ ShardIterator string }
		if w.ask(ctx, "kinesis", "Kinesis_20131202.GetShardIterator", map[string]any{"StreamName": s.name, "ShardId": shard.ShardId, "ShardIteratorType": "LATEST"}, &at) != nil {
			return
		}
		shards[shard.ShardId] = at.ShardIterator
	}
	s.shards = shards
}
