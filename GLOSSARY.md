# ClaimFlow

Helps a shipper decide whether to pay or dispute each invoice a carrier sends. The system gathers evidence and recommends; a person always decides.

## Language

### Shipping and billing

**Shipper**:
The company that books freight and receives carrier invoices. ClaimFlow works on the shipper's behalf.
_Avoid_: Customer, client

**Carrier**:
The company that moves the freight and bills the shipper for it.
_Avoid_: Vendor, courier

**Booking**:
The shipper's agreement with a carrier for one shipment, including the agreed rate and promised delivery date.
_Avoid_: Order, shipment

**Carrier Invoice**:
A carrier's request for payment against a booking.
_Avoid_: Bill

**Exception Report**:
Free text describing what went wrong with a delivery.
_Avoid_: Damage note, complaint

### Triage

**Case**:
One submitted carrier invoice under review, together with its exception report if there is one.
_Avoid_: Claim (in freight, a demand for compensation), ticket

**Rule Flag**:
A discrepancy found by comparing a carrier invoice with known data, without interpreting any text.
_Avoid_: Error, violation

**Exact Duplicate**:
A carrier invoice with the same carrier and invoice number as an earlier one.

**Suspected Duplicate**:
A carrier invoice with a new invoice number for a booking that was already invoiced. It may be a legitimate extra charge.

**Unconfirmed Delivery**:
A booking that has been invoiced but has no recorded delivery date.

**Extraction**:
The dispute category, quoted clause and confidence read from an exception report. It states what the report says, not what to do about it.
_Avoid_: Verdict, LLM decision

**Dispute Category**:
The kind of problem an exception report describes: damage, shortage, late delivery, unauthorized charge or other.

**Quoted Clause**:
The exact words in an exception report that support its dispute category.

### Outcome

**Recommendation**:
The system's suggestion for a case: approve, dispute or manual review.
_Avoid_: Decision, verdict

**Manual Review**:
A recommendation stating that the evidence is missing, weak or conflicting, so the system suggests neither approving nor disputing.

**Reviewer**:
The person who decides a case.
_Avoid_: Admin

**Operator**:
The person who runs the service: runs migrations and seeding, creates reviewers and deploys, using the owner connection. Not a role in the service itself.
_Avoid_: Admin

**Decision**:
A reviewer's final choice to approve a carrier invoice for payment or dispute it. Every case needs one, and it cannot be changed.
_Avoid_: Verdict, payout approval

**Override**:
A decision that goes against an approve or dispute recommendation. Deciding a manual review case is not an override, though both need a reason.
