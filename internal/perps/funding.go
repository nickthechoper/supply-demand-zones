package perps

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
)

type Tick struct {
	ID           int
	Time         time.Time
	Mark         float64
	Index        float64
	Funding      float64
	OpenInterest float64
	Longs        int
	Shorts       int
}

type TickStore interface {
	SavePerpTicks(ticks []Tick) error
}

type FundingStore interface {
	SaveFunding(id int, rates []FundingRate) error
	FundingRange(id int) (oldest, newest time.Time, err error)
	FundingComplete(id int) (bool, error)
	SetFundingComplete(id int) error
}

type FundingSyncer struct {
	Store       FundingStore
	Client      *Client
	Watcher     *Watcher
	Pacing      time.Duration
	BackfillMax int
}

const (
	fundingIdle     = 30 * time.Minute
	fundingBusy     = time.Minute
	fundingCooldown = 2 * time.Minute
	fundingPageMax  = 200
)

func (f *FundingSyncer) Run(ctx context.Context) {
	if f.Client == nil {
		f.Client = NewClient()
	}
	if f.Pacing <= 0 {
		f.Pacing = 1200 * time.Millisecond
	}
	if f.BackfillMax <= 0 {
		f.BackfillMax = 10
	}
	for {
		wait := fundingIdle
		if f.Watcher.Snapshot().UpdatedAt.IsZero() {
			wait = fundingBusy
		} else if f.syncAll(ctx) {
			wait = fundingBusy
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (f *FundingSyncer) syncAll(ctx context.Context) (pending bool) {
	for _, a := range f.Watcher.Snapshot().Assets {
		more, err := f.sync(ctx, a.ID)
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			log.Printf("perps: funding history for %s: %v", a.Name(), err)
			if strings.Contains(err.Error(), "429") {
				if !f.sleep(ctx, fundingCooldown) {
					return false
				}
			}
			pending = true
			continue
		}
		pending = pending || more
	}
	return pending
}

func (f *FundingSyncer) sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (f *FundingSyncer) page(ctx context.Context, id int, end time.Time) ([]FundingRate, bool, error) {
	if !f.sleep(ctx, f.Pacing) {
		return nil, false, ctx.Err()
	}
	rates, more, err := f.Client.FundingBefore(ctx, id, end)
	if err != nil {
		return nil, false, err
	}
	if err := f.Store.SaveFunding(id, rates); err != nil {
		return nil, false, err
	}
	return rates, more, nil
}

func (f *FundingSyncer) sync(ctx context.Context, id int) (bool, error) {
	oldest, newest, err := f.Store.FundingRange(id)
	if err != nil {
		return false, err
	}
	end := time.Now()
	for range fundingPageMax {
		rates, more, err := f.page(ctx, id, end)
		if err != nil {
			return false, err
		}
		if len(rates) == 0 {
			if newest.IsZero() {
				return false, f.Store.SetFundingComplete(id)
			}
			break
		}
		last := rates[len(rates)-1].Time
		if newest.IsZero() {
			oldest = last
		}
		if !more {
			if err := f.Store.SetFundingComplete(id); err != nil {
				return false, err
			}
			return false, nil
		}
		if newest.IsZero() || !last.After(newest) {
			break
		}
		end = last.Add(-time.Millisecond)
	}
	if oldest.IsZero() {
		return false, errors.New("no funding stored")
	}

	complete, err := f.Store.FundingComplete(id)
	if err != nil || complete {
		return false, err
	}
	end = oldest.Add(-time.Millisecond)
	for range f.BackfillMax {
		rates, more, err := f.page(ctx, id, end)
		if err != nil {
			return true, err
		}
		if len(rates) == 0 || !more {
			return false, f.Store.SetFundingComplete(id)
		}
		end = rates[len(rates)-1].Time.Add(-time.Millisecond)
	}
	return true, nil
}
