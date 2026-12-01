These three public JSON vectors come from the official TypeScript SDK's
`src/__tests__/quote-signature.test.ts`, commit
`ae8b24e064785c8cba8081263e03e52fed4de089`:
https://github.com/defuse-protocol/one-click-sdk-typescript/blob/ae8b24e064785c8cba8081263e03e52fed4de089/src/__tests__/quote-signature.test.ts

They retain the upstream staging signatures, public addresses and amounts.
They were converted from object literals to JSON without changing values.
The staging key verifies only in the package's unexported test helper; the
production client accepts only its fixed production manager key.

SHA256:

- official-dry.json: b6805c4c937cff88d7334c99e121bc8e24c81873c4a7ce4ff69163c9de347bf3
- official-live.json: 5c18820a8de5b1fcf5ce72c3a9d243dbc8dc8514f45335826f9a86afd3f7ec19
- official-status-quote.json: bea53de9eb720632bdd77f71f6595c86eaa4ca79e06e08e31da4e11a08a09c4e

The upstream SDK is ISC licensed; its original notice is retained in LICENSE.
These are frozen independent compatibility
fixtures, not current quotes, funded test accounts or production approvals.
