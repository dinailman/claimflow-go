package eval

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dinailman/claimflow-go/internal/backoff"
	"github.com/dinailman/claimflow-go/internal/extraction"
)

const (
	// maxAttempts is for one case, when the model does not answer in time or is unavailable.
	maxAttempts = 3
	// maxRateLimits is how many refusals in a row are waited out. With doubling delays that
	// outlasts a limit per minute. A limit per day is better resumed later.
	maxRateLimits = 6
	// maxUnanswered is how many cases in a row may go unanswered before the model counts as
	// down, so that an outage does not use up the quota.
	maxUnanswered = 2
	// maxPace bounds how far rate limits can slow the run down.
	maxPace = time.Minute
)

// Live asks the real model and saves what it says.
type Live struct {
	Gemini     *extraction.Gemini
	Model      string
	Recordings Recordings
	Pace       time.Duration // between the starts of two requests
	Log        io.Writer
}

// Run asks about each case that has no up-to-date recording, so a run that was cut short
// continues where it stopped, and a good recording is never replaced. Every response is
// saved, including one that the service cannot use: asking again until the answer is good
// would hide a miss. A request without a response changes nothing.
func (l Live) Run(ctx context.Context, cases []Case) error {
	var pending []Case
	var worstCase int64
	for _, c := range cases {
		if _, err := l.Recordings.replay(c, l.Model); err != nil {
			pending = append(pending, c)
			worstCase += maxAttempts * l.Gemini.WorstCaseCost(string(c.Report))
		}
	}
	fmt.Fprintf(l.Log, "%s: %d of %d cases have a current recording, %d to ask.\n", l.Model, len(cases)-len(pending), len(cases), len(pending))
	if len(pending) == 0 {
		return nil
	}
	fmt.Fprintf(l.Log, "Estimated worst-case cost at list price: %s, if every request used all its tokens and was billed %d times.\n", microDollars(worstCase), maxAttempts)
	fmt.Fprintf(l.Log, "One request every %v, so at least %v. Rate limits make it slower.\n", l.Pace, time.Duration(len(pending)-1)*l.Pace)

	p := &pacer{pace: l.Pace}
	unanswered, inARow := 0, 0
	for i, c := range pending {
		call, err := l.ask(ctx, p, c)
		if errors.Is(err, errNoAnswer) {
			fmt.Fprintf(l.Log, "[%d/%d] %s: %v\n", i+1, len(pending), c.ID, err)
			unanswered++
			if inARow++; inARow == maxUnanswered {
				return fmt.Errorf("the model seems to be down, stopped after %d cases in a row without an answer; what was answered is saved, so run this again later to continue", inARow)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("stopped at %s: %w; what was answered is saved, so run this again to continue", c.ID, err)
		}
		inARow = 0
		if err := l.Recordings.save(c, extraction.NewRecording(l.Model, string(c.Report), call, time.Now())); err != nil {
			return err
		}
		fmt.Fprintf(l.Log, "[%d/%d] %s: %s in %v\n", i+1, len(pending), c.ID, call.Outcome, call.Latency.Round(time.Millisecond))
	}
	if unanswered > 0 {
		return fmt.Errorf("%d cases got no answer; the others are saved, so run this again to ask only about those", unanswered)
	}
	return nil
}

var errNoAnswer = errors.New("no answer")

// ask returns the first call that got a response. An error other than errNoAnswer would end
// every other case the same way.
func (l Live) ask(ctx context.Context, p *pacer, c Case) (extraction.Call, error) {
	failed, limited := 0, 0
	for {
		if err := p.wait(ctx); err != nil {
			return extraction.Call{}, err
		}
		_, call, err := l.Gemini.Ask(ctx, string(c.Report))
		switch {
		case len(call.Response) > 0:
			return call, nil
		case ctx.Err() != nil:
			return call, ctx.Err()
		case extraction.IsRateLimited(err):
			if limited++; limited == maxRateLimits {
				return call, errors.New("still rate limited after several waits, so the quota may be used up for today")
			}
			p.pace = max(p.pace, min(2*p.pace, maxPace))
			wait := p.holdOff(max(extraction.RetryAfter(err), backoff.Delay(l.Pace, limited)))
			fmt.Fprintf(l.Log, "  rate limited: waiting %v, then one request every %v\n", wait.Round(time.Millisecond), p.pace)
		case backoff.IsPermanent(err):
			return call, err
		default:
			if failed++; failed == maxAttempts {
				return call, fmt.Errorf("%w after %d attempts: %w", errNoAnswer, failed, err)
			}
			p.holdOff(max(extraction.RetryAfter(err), backoff.Delay(l.Pace, failed)))
		}
	}
}

// pacer spaces out the starts of requests.
type pacer struct {
	pace time.Duration
	next time.Time
}

func (p *pacer) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(p.next)):
		p.next = time.Now().Add(p.pace)
		return nil
	}
}

// holdOff delays the next request by at least d, and returns how long that will be.
func (p *pacer) holdOff(d time.Duration) time.Duration {
	if at := time.Now().Add(d); at.After(p.next) {
		p.next = at
	}
	return time.Until(p.next)
}
