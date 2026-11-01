# Experiment presentation — spoken script

This is the script for `EXPERIMENT-PRESENTATION.pptx` / `.pdf` (Midterm Mastery Part 2), the same text as the speaker notes, with rough timing per slide. At a natural pace it runs about 4.5 minutes.

**Slide 1 — Title (~15 s)**

This is my experiment presentation for the second part of the midterm mastery. I ran three experiments on the file transfer play service: how packet loss turns into failed downloads, what each retry costs the backend, and whether the auto scalers notice. I ran each one locally first, then on AWS.

**Slide 2 — The service, and the one detail that matters (~35 s)**

A client calls an ALB. A Go gateway translates the request into a custom UDP protocol, and an NLB forwards it to backends that read the file from S3. The detail that matters is the retry protocol. The backend sends the file as 64-byte datagrams. Then the gateway sends one retry message for every missing chunk, all at once, for up to five rounds. Each retry makes the backend fetch and chunk the whole file again, and the backend's queue holds only 32 messages. When it is full, messages are dropped silently.

**Slide 3 — Exp 1: large files fail where retries should be plenty (~45 s)**

I varied file size and simulated loss, one download at a time. A chunk is lost only if all six of its sends fail, so pure probability predicts at least 93.7 percent success in every cell. Instead, a 4 megabyte file at just 1 percent loss failed ten times out of ten. To test the cause, I changed only the backend's worker count, which sets the queue size. With 32 workers instead of 8, that cell went from 0 out of 10 to 5 out of 5. The logs account for every retry: in all 250 runs, sent equals handled plus dropped, and 89 percent were dropped at the queue.

**Slide 4 — Exp 1: retries recover a fixed number per round (~30 s)**

If retries were independent, almost every chunk would come back in the first round. Instead, missing chunks fall in a straight line, about a hundred per round. That is the queue plus whatever eight workers finish while thousands of retries arrive at once. So the limit is five rounds times the queue's capacity, not the loss rate. That is why changing the worker count moved the cliff.

**Slide 5 — Exp 1 on AWS: earlier cliff, and a second loss source (~40 s)**

On AWS the cliff came earlier: 512 kilobytes went from ten out of ten locally to zero out of ten. Every saturated round recovered exactly 40 chunks, which is 32 queue slots plus 8 workers. Each retry now waits on an S3 read, so no worker finishes during the burst. As a control, I redeployed with simulated loss at zero, and 512 kilobytes still failed every time. The backend sends thousands of datagrams back to back, and 7 to 52 percent of them never arrive. The download misses thousands of chunks and can recover at most 200.

**Slide 6 — Exp 2: resending 64 bytes reads the whole file (~30 s)**

Experiment 2 needed no new runs. Every OPEN or retry the backend handles fetches the file once, so the log lines count full-file reads. For the 4 megabyte file that 32 workers rescued, the backend read 2.8 gigabytes to deliver 4 megabytes: 0.15 percent goodput. With 8 workers it read 1.2 gigabytes and delivered nothing. So more workers is not a fix; it only pays the cost.

**Slide 7 — Exp 3: auto scaling fires at the wrong tier (~50 s)**

Experiment 3 used Locust, adding four users every six minutes, because a scaling alarm needs three minutes above target. I first guessed that dropped messages cost no CPU, so the backend would never scale. That was wrong. CPU sat near 70 percent, and the backend reached its maximum of four tasks in ten minutes. It did not help, because the NLB keeps each download on one task, so one download's retry storm always hits one queue. Meanwhile the gateway never scaled. At 24 users, 96 percent of requests failed, yet its metric peaked at 97 against a target of 100, because it counts requests, not failures. A failing download also holds a gateway slot for up to half a minute, so users see 503s.

**Slide 8 — Closing (~25 s)**

To sum up: retries have no flow control, and each one costs a full file read. Auto scaling cannot fix that. It adds capacity at the wrong tier and watches the wrong signal. The service needs flow control: pace or batch retries, cache the chunks, pace the first send, and scale on failures, not on request counts. That last fix is only a configuration change. Thank you.
