# 05: Turn exception reports into evidence

**What to build:** When a case has an exception report, an extraction supplies a dispute category, quoted clause and confidence. The case shows whether the quoted clause really appears in the report, and the complete policy combines it with the rule flags. This uses a deterministic fake extractor, so it runs without an API key.

**Blocked by:** 02

**Status:** ready-for-agent

- [ ] A case shows the dispute category, quoted clause, confidence and whether the quote was verified
- [ ] Quote checking matches whole words, ignoring case and spacing; an empty quote is never verified
- [ ] Unknown categories and confidence outside 0 to 1 are treated as a failed extraction
- [ ] A verified damage, shortage, late delivery or unauthorized charge recommends dispute
- [ ] Confidence below 0.7 or an unverified quote recommends manual review
- [ ] Category `other` recommends manual review, even with an overcharge flag
- [ ] A report of late delivery recommends manual review when the booking shows it was on time
- [ ] A failed extraction recommends manual review, shows why, and keeps the rule flags visible
- [ ] An exact duplicate recommends dispute whatever the extraction says
- [ ] The extractor is not called when there is no exception report
- [ ] One test tries every combination of evidence and proves that an unverified quote never supports a dispute, approval needs no flags and no report, and missing evidence never leads to approval
- [ ] The extractor runs outside any database transaction
