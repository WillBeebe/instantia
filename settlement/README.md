# A receipt for evidence delivery

A replay can refute a claim and still earn the worker credit for delivering the evidence. The signed task asks for that delivery alone. The caller is responsible for checking the replay and reporting what happened to the claim.

`settlement.Run(claimSHA256, evidence)` takes a lowercase hexadecimal SHA-256 claim digest and the exact nonempty replay bytes. It returns a summary with identifiers, digests, the delivery outcome and the worker’s standing for this single disclosed attempt. It includes no keys, signatures or raw evidence.

## Verify a saved handoff

1. Call `pins, proof, err := settlement.Issue(claimSHA256, evidence)` after checking the replay. Stop on error. The demo creates three fresh signing identities for the owner, worker and witness. The witness checks the bytes against the signed report before the owner accepts delivery.
2. Retain the expected claim, task, result, worker and witness pins separately. A consumer needs an independently authenticated source for these expectations. Keep the original bytes and the JSON-serializable proof, which includes public keys and signatures. Bound input sizes before decoding external files.
3. Call `report, err := settlement.Verify(pins, proof, evidence)`. Reject any error. Run the original replay check separately to establish the meaning of the evidence.

The task commits to a single output named `counterexample`. The method digest binds the claim to the replay format. Nexum checks the signed handoff, acceptance criteria, report, output commitment and supplied bytes.

```go
method := nex.Hash([2]string{"instantia/replay/v1", claimSHA256})
acceptance := nex.Hash([4]string{"nex/required-method/v1", nex.Hash(settlement.Criteria), method, settlement.Slot})
```

Nectere’s Fides verifies the worker’s selected receipt against the retained task and result. Its count of one accepted delivery says nothing about other attempts, future eligibility or the truth of a claim.

## Limits

The demo signs all three roles in one local process. It demonstrates separate signing keys under one operator. It cannot establish independent ownership or a complete history. Reissuing the same evidence generates fresh identities and receipt hashes. Use the original proof to verify a prior delivery. Keep pins separate because a party replacing both pins and proof can substitute its own run.

Run `go test -mod=readonly ./settlement` from the repository root for offline replay, wrong-pin and tampering checks.
