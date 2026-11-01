| users | minutes | requests | 200 | 503 | 504 | backend tasks (end) | backend CPU avg | backend CPU max | Overloaded / min | RETY handled / min | ALB requests / target / min |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 4 | 0-6 | 81 | 36% | 0% | 64% | 2 | 70% | 93% | 27,879 | 1,165 | 6 |
| 8 | 6-12 | 162 | 25% | 14% | 60% | 4 | 71% | 96% | 33,545 | 1,931 | 13 |
| 12 | 12-18 | 354 | 17% | 55% | 28% | 4 | 71% | 99% | 50,080 | 2,485 | 29 |
| 16 | 18-24 | 605 | 9% | 75% | 16% | 4 | 66% | 97% | 46,931 | 2,407 | 50 |
| 20 | 24-30 | 879 | 7% | 82% | 11% | 4 | 70% | 97% | 41,881 | 2,401 | 72 |
| 24 | 30-36 | 1134 | 4% | 88% | 8% | 4 | 71% | 98% | 48,024 | 2,350 | 92 |

Scaling activities: backend at minute 6.6: Setting desired count to 3.; backend at minute 9.6: Setting desired count to 4.
