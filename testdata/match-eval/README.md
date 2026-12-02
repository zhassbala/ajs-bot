# Match evaluation calibration

[calibration.csv](calibration.csv) contains 30 fictional vacancy and CV pairs with ten manually assigned labels per category. Each scenario summarizes the vacancy requirement and the corresponding CV evidence. The labels describe the pair from a human review perspective.

The rule outcomes and shadow scores are simulated. The fixture exercises report calculations and review workflows, including false admissions, false exclusions, skipped scoring and equality at the threshold. Use the fixture to check those workflows before measuring performance on reviewed cases.

- `go_stage` records whether the Go path scored the pair, excluded it, or removed it during prefiltering. `go_score` is present only for scored pairs.
- `threshold` is the minimum score for admission. An otherwise eligible pair at the threshold qualifies.
- `shadow_score` represents a simulated assessment even when the Go path removed the pair. Location and authorization gates can independently exclude a technically strong pair.
- `required_unknown` counts requirements with insufficient evidence. Explicit evidence that contradicts a requirement does not count as unknown.
- `manual_label` uses `fit` for established fit, `borderline` for cases that warrant review, and `not_fit` for clearly unmet or unsupported core requirements.
