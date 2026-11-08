# Experiment presentation — spoken script

Script for `EXPERIMENT-PRESENTATION.pptx` / `.pdf` (Midterm Mastery Part 2), also the slides' speaker notes. About 660 words; at a natural pace, roughly 4 minutes 30 seconds.

---

**Slide 1 — Title (~12 s)**

Three experiments on the file transfer play service. How packet loss turns into failed downloads, what each retry costs the backend, and whether the auto scalers notice. Each one locally first, then on AWS.

---

**Slide 2 — The service, and the one detail that matters (~30 s)**

A client calls an ALB. A gateway translates the request into a custom UDP protocol, and an NLB forwards it to backends that read from S3.

The detail that matters is the retry protocol. The backend sends the file as sixty-four-byte datagrams. The gateway then sends one retry message for every missing chunk, all at once, for up to five rounds. Each retry makes the backend fetch and chunk the whole file again. And the backend's queue holds thirty-two messages. When it is full, messages are dropped silently.

---

**Slide 3 — Exp 1: large files fail where retries should be plenty (~45 s)**

I varied file size and simulated loss, one download at a time.

A chunk is only lost for good if one OPEN and five retries all fail. So pure probability predicts at least ninety-four percent success in every cell. Instead, a four-megabyte file at one percent loss failed ten times out of ten.

To test the cause I changed one thing: the backend's worker count, which sets the queue size. With thirty-two workers instead of eight, that same cell went from zero out of ten to five out of five. Nothing else changed — not the loss rate, not the file, not the client.

And the logs account for every retry. Across all two hundred fifty runs, retries sent equals retries handled plus queue drops, exactly. For the four-megabyte case, eighty-nine percent were dropped at the queue.

---

**Slide 4 — Exp 1: retries recover a fixed number per round (~25 s)**

If retries were independent, almost everything would come back in the first round. Instead, missing chunks fall in a straight line — about a hundred per round.

That is the queue, plus whatever the workers finish while thousands of retries arrive at once. So the real limit is five rounds times the queue's capacity. The loss rate only decides how far above that limit you start.

---

**Slide 5 — Exp 1 on AWS: the cliff moves earlier (~30 s)**

On AWS the cliff came earlier. Five hundred twelve kilobytes went from ten out of ten locally to zero out of ten.

Every saturated round recovered exactly forty chunks — thirty-two queue slots plus eight workers. Each retry now waits on an S3 read, so no worker finishes during the burst.

I also redeployed with simulated loss at zero as a control. It still failed every time: the backend's own burst of datagrams loses seven to fifty-two percent on the way. So the problem is the unpaced burst itself, not the loss I injected.

---

**Slide 6 — Exp 2: resending sixty-four bytes reads the whole file (~25 s)**

Experiment two needed no new runs. Every OPEN or retry fetches the file once, so the existing log lines count full-file reads.

For the four-megabyte download that thirty-two workers rescued, the backend read two-point-eight gigabytes to deliver four megabytes. With eight workers it read one-point-two gigabytes and delivered nothing.

So more workers is not a fix. It only pays the cost.

---

**Slide 7 — Exp 3: scaling fires at the wrong tier, on the wrong signal (~50 s)**

Locust, four more users every six minutes, because a scaling alarm needs three minutes above target.

I expected dropped messages to cost no CPU, so the backend would never scale. That was wrong. CPU sat near seventy percent, and the backend hit its maximum of four tasks within ten minutes.

It did not help. The NLB keeps one download on one task, so a single download's retry storm always hits one thirty-two-slot queue. More tasks only spread different downloads. And a failure takes half a minute, while scaling out takes five.

Meanwhile the gateway never scaled at all. At twenty-four users, ninety-six percent of requests were failing, and its metric peaked at ninety-seven against a target of one hundred. It counts requests, not failures. The failure count was sitting right there in CloudWatch, around a hundred eighty per minute. Nothing was watching it.

---

**Slide 8 — Closing (~20 s)**

Retries have no flow control, and each one costs a full file read. Auto scaling cannot fix that — it adds capacity at the wrong tier and watches the wrong signal.

The fixes: pace or batch the retries, cache the chunks, pace the first send, and scale the gateway on failures instead of request counts.

That last one is a configuration change. Thank you.
