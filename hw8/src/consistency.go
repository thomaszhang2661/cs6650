package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// POST /experiments/consistency?trials=100&writers=10&consistent=false
//
// Runs the three read-after-write scenarios inside the service, so there is no
// network gap between the write and the read (from a laptop the ~30 ms round
// trip would hide most of DynamoDB's replication delay):
//
//  1. create a cart, then read it immediately;
//  2. add an item, then read the cart immediately;
//  3. `writers` goroutines add 1 unit of the same product to one cart at once,
//     then read the final quantity.
//
// A read is "stale" if it misses the write that was just acknowledged. For
// each stale read the service keeps re-reading every 5 ms and records how long
// until the write became visible.
func (a *API) consistencyExperiment(c *gin.Context) {
	trials, _ := strconv.Atoi(c.DefaultQuery("trials", "100"))
	writers, _ := strconv.Atoi(c.DefaultQuery("writers", "10"))
	if trials < 1 || trials > 1000 || writers < 1 || writers > 50 {
		bad(c, "trials must be 1-1000 and writers 1-50")
		return
	}
	consistent := c.Query("consistent") == "true"
	ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Minute)
	defer cancel()

	res := gin.H{"store": a.store.Name(), "consistent_read": consistent, "trials": trials}
	createStale, createLag, err := a.readAfterCreate(ctx, trials, consistent)
	if err != nil {
		a.storeErr(c, err)
		return
	}
	addStale, addLag, err := a.readAfterAdd(ctx, trials, consistent)
	if err != nil {
		a.storeErr(c, err)
		return
	}
	lost, final, err := a.concurrentAdds(ctx, writers)
	if err != nil {
		a.storeErr(c, err)
		return
	}
	res["create_then_get"] = gin.H{"stale_reads": createStale, "max_ms_until_visible": createLag}
	res["add_then_get"] = gin.H{"stale_reads": addStale, "max_ms_until_visible": addLag}
	res["concurrent_adds"] = gin.H{"writers": writers, "final_quantity": final, "lost_updates": lost}
	c.JSON(http.StatusOK, res)
}

// waitVisible re-reads until ok(cart) holds and returns how long that took.
func (a *API) waitVisible(ctx context.Context, id int, consistent bool, ok func(Cart, error) bool) (float64, error) {
	start := time.Now()
	for time.Since(start) < 10*time.Second {
		cart, err := a.store.GetCart(ctx, id, consistent)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return 0, err
		}
		if ok(cart, err) {
			return float64(time.Since(start).Microseconds()) / 1000, nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return -1, nil
}

func (a *API) readAfterCreate(ctx context.Context, trials int, consistent bool) (int, float64, error) {
	stale, worst := 0, 0.0
	for i := 0; i < trials; i++ {
		id, err := a.store.CreateCart(ctx, 900000+i)
		if err != nil {
			return 0, 0, err
		}
		_, err = a.store.GetCart(ctx, id, consistent)
		if errors.Is(err, ErrNotFound) {
			stale++
			lag, err := a.waitVisible(ctx, id, consistent, func(_ Cart, err error) bool { return err == nil })
			if err != nil {
				return 0, 0, err
			}
			worst = max(worst, lag)
		} else if err != nil {
			return 0, 0, err
		}
	}
	return stale, worst, nil
}

func (a *API) readAfterAdd(ctx context.Context, trials int, consistent bool) (int, float64, error) {
	id, err := a.store.CreateCart(ctx, 900999)
	if err != nil {
		return 0, 0, err
	}
	stale, worst := 0, 0.0
	for i := 1; i <= trials; i++ {
		// Product 1 accumulates i units; the read must see exactly i.
		if err := a.store.AddItem(ctx, id, 1, 1); err != nil {
			return 0, 0, err
		}
		want := i
		has := func(cart Cart, err error) bool {
			return err == nil && len(cart.Items) > 0 && cart.Items[0].Quantity >= want
		}
		cart, err := a.store.GetCart(ctx, id, consistent)
		if !has(cart, err) {
			stale++
			lag, err := a.waitVisible(ctx, id, consistent, has)
			if err != nil {
				return 0, 0, err
			}
			worst = max(worst, lag)
		}
	}
	return stale, worst, nil
}

func (a *API) concurrentAdds(ctx context.Context, writers int) (int, int, error) {
	id, err := a.store.CreateCart(ctx, 901000)
	if err != nil {
		return 0, 0, err
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.store.AddItem(ctx, id, 7, 1)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return 0, 0, err
		}
	}
	// Read with a strongly consistent read so only lost updates count, not lag.
	cart, err := a.store.GetCart(ctx, id, true)
	if err != nil {
		return 0, 0, err
	}
	final := 0
	if len(cart.Items) > 0 {
		final = cart.Items[0].Quantity
	}
	return writers - final, final, nil
}
