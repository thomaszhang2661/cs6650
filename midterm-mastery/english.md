Here is the full English script, the same text as the speaker notes in the .pptx, with a rough timing for each slide. Read at a natural pace, it runs about 4 to 4.5 minutes.

**Slide 1 — Title (~20 s)**

Today I'll talk about Parnas's 1972 paper on how to split a system into modules. His answer is simple and still surprisingly sharp: split around the design decisions that are likely to change, not around the steps the program executes. I'll cover the paper's key insights, show where they appear in my own homework, and then connect them to scalability.

**Slide 2 — Same code, two very different systems (~45 s)**

Parnas builds the same KWIC index system twice. The two versions can compile to identical running code, yet they are completely different systems to change, to build in parallel, and to understand. In the first one, split by processing steps like a flowchart, the in-memory data format is the interface. So a decision like "keep every line in core" or "pack four characters per word" leaks into every module, and changing it means editing all of them. In the second one, that decision is hidden inside a Line Storage module that only exposes functions like CHAR and SETCHAR. The same change touches one module.

**Slide 3 — Interfaces are promises (~30 s)**

I also like that Parnas critiques his own design. His Circular Shifter interface promised that the shifts would come out in a particular order. Nobody needed that, but because it was promised, it ruled out a perfectly good implementation that generates the shifts already sorted. So the lesson is not only to hide decisions. An interface should also promise as little as possible, because every promise becomes a constraint you can no longer change.

**Slide 4 — HW6: ProductStore is my Line Storage (~50 s)**

This shows up directly in my HW6 product search service. Every handler talks to a ProductStore through four methods. How products are stored and locked is hidden inside it. Going from HW5 to HW6, I replaced a map with a read-write lock by a sync.Map, and the handlers did not change at all. That is Modularization 2. And Search avoids the Circular Shifter mistake: it documents that which products get checked is unspecified. Go 1.24 rewrote sync.Map internally, from two hash maps to a hash trie, which changed iteration behavior, and nothing in my code broke. The OpenAPI spec plays the same role one level up: clients and my Locust test depend on the contract, not on my code.

**Slide 5 — Parnas's efficiency warning, measured (~40 s)**

Parnas is honest that his better design can be slower, because modules call each other much more often. In 1972 he could fix that by inlining at assembly time. In a distributed system those calls cross the network. My HW6 load test makes the cost concrete: the server spends about a quarter of a millisecond on a search, but the round trip from my laptop is about 33 milliseconds, more than a hundred times the work itself. So information hiding still holds, but service interfaces must be much coarser than character-level functions. One search call returns up to twenty products, instead of twenty calls.

**Slide 6 — Three ways it scales (~50 s)**

How does this relate to scalability? Three ways. Load: in HW6 Part III, a load balancer spread the same sixty users over two and then three identical tasks, and CPU per task fell from about 72 to 55 percent. That only works because every task is interchangeable. My code also shows the failure mode: UpdateExisting writes into one task's memory, so after scaling out, another task can return stale data. Where state lives is exactly the kind of decision that must be hidden and owned in one place. Teams: abstract interfaces let small teams work and deploy independently. And change: as the system grows, the cost of a change stays local.

**Slide 7 — Closing (~30 s)**

To sum up, Parnas gives a precise criterion for something we still struggle with: where to draw a service boundary. Draw it around a decision that is likely to change. His other ideas map just as directly: shared tables are today's shared database, inlining becomes the need for coarse APIs, and his acyclic uses hierarchy becomes avoiding circular service dependencies, which limits cascading failures. The one thing that has changed since 1972 is the price of a boundary, so draw them coarse. Thank you.
