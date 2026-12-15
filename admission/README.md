# Optional admission drill

`admission.Run(claimSHA256)` takes a caller-selected 64-character lowercase hex digest. It rehearses the following checks locally using synthetic participants and ephemeral keys.

1. Forum verifies a signed, available listing for this replay. Probatio checks a one-question fixture credential for the witness, claim, model and toolchain.
2. Pactum negotiates and verifies two approvals for the exact claim, one minute, local data, zero cost, independent review and required human approval.
3. Posta encrypts an invitation carrying the claim reference and agreement digest. The temporary mailbox opens it once and rejects a duplicate after reopening. The drill removes the mailbox on return.
4. Fabrica reserves one simulated CPU and 256 MiB under the agreement digest, checks the active reservation, releases it and verifies that the old reservation cannot be used.

`admission.CheckAgreement(agreement, pins, claimSHA256, start, now)` can verify supplied Pactum terms separately. Supply trusted public keys for `requester` and `witness` independently, along with the expected whole-second start time. The verifier checks signatures, the exact initial proposal and the one-minute window.

**No execution authority.** The report always records `authorization_granted: false`. The drill neither checks claim contents nor executes the replay. One process controls both parties. A fixture score cannot establish real worker competence. A valid agreement still requires separate human approval, operator policy and independent review. The report carries no transferable proof, keys or machine details.

Run `go test -mod=readonly ./admission` from the repository root.
