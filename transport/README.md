# Prepare a Comlink handoff offline

`transport.Prepare` verifies an Instantia evidence delivery and prepares the parameters for the [Comlink handoff_send tool](https://github.com/WillBeebe/comlink/blob/29346babf6836639e0b0d0892b425b7b12fd64bb/internal/handset/agreement_mcp.go#L426-L448). It performs no network activity. The caller decides whether to send anything. Actual delivery requires a persistent Comlink handset with the tool available and an approved, answered call.

```go
request, err := transport.Prepare(callID, pins, proof, evidence)
if err != nil {
    return err
}
params, err := json.Marshal(request)
if err != nil {
    return err
}
```

The `params` object has `name` set to `handoff_send`. Its `arguments` contain `call`, `handoff`, `expected_task_id` and `expected_result_hash`. The handoff contains public keys, signatures and task metadata. Keep it separate from a public report. Sharing the evidence bytes requires a separate decision and transfer.

At revision `29346ba`, Comlink’s MCP SDK infers arrays for Go byte slices. Ordinary Go JSON encodes them as base64 strings and fails the handset’s schema validation. Marshal the prepared request or its `Arguments` value to send public keys and signatures as integer arrays. The handset decodes the original Go bytes before signature verification.

## Verify at the receiver

Call `transport.VerifyReceived(retainedPins, receivedHandoff, evidence)` with an independently authenticated copy of the [settlement pins](../settlement/README.md) and the original evidence bytes. The receiver recomputes Fides standing for this one handoff. Never substitute the sender’s expected hashes for the receiver’s own pins. Verification covers the evidence delivery. The caller still needs to check the replay and decide what the evidence means.

## Offline interoperability test

With the pinned public Comlink commit available in a trusted local checkout and its Go dependencies already cached, run from the Instantia root.

```sh
INSTANTIA_COMLINK_CHECKOUT="$PWD/../comlink" GOPROXY=off \
  go test -mod=readonly -count=1 -v ./transport
```

The opt-in test exports Comlink into a temporary directory. An in-memory MCP client checks the real tool schema and stops before opening a phone. Two temporary Comlink agreement stores then prepare, receive, acknowledge and retrieve the signed handoff. Instantia checks the retrieved handoff against its retained pins and evidence. The test leaves both source checkouts untouched and makes no live calls. It exercises neither remote routing nor network delivery.
