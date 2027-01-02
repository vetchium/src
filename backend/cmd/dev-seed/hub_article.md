Teams lose decisions faster than they lose code. This is how we write them
down, what a **good record** holds, and what we *stopped* doing.

![A bar chart of open questions before and after written decisions](article-image:{{first-image}})

# Why we write decisions down

A decision that lives only in a meeting is ~~remembered~~ argued again. A short
record answers three questions:

1. What did we decide?
2. What did we reject, and why?
3. When do we look at it again?

# What a record holds

| Part | Length | Who writes it |
| :--- | :---: | ---: |
| Context | 5 lines | The proposer |
| Decision | 1 line | The owner |
| Review date | 1 line | The team |

- One record for each decision.
  - Link older records instead of copying them.
- Keep it where the code is.

Our checklist for a new record:

- [x] Name the owner
- [x] Write the rejected options
- [ ] Set a review date

> A record is for the person who joins next year, not for the people in the
> room.

## A record as a file

We keep each record as a file, such as `decisions/0007-queue.md`. A script
lists the ones that are due:

```python
from datetime import date

def due(records, today=date.today()):
    return [r.title for r in records if r.review_on <= today]
```

# What it costs

Writing takes about $t_w = 20$ minutes. Asking again costs the time of every
person in the room:

$$
C = \sum_{i=1}^{n} r_i \cdot d
$$

Here $r_i$ is the hourly cost of person $i$, and $d$ is the length of the
meeting in hours.

# How a decision moves

```mermaid
flowchart LR
    A[Proposal] --> B{Agreed?}
    B -- Yes --> C[Record]
    B -- No --> A
    C --> D[Review]
```

![A bar chart of meeting hours in each quarter](article-image:{{second-image}})

---

The idea of a short decision record is old.[^adr] The format is on
[our example page](https://example.com/decision-records), and
https://example.com/templates has blank copies.

[^adr]: Many teams call it an architecture decision record.
