# Topic signup contract (blog form)

What a blog's signup form sends to a publisher instance, and what the
publisher does with it.

## Setup, once per registrant group

1. The publisher declares topics in `server.topics.items`. A topic's
   `slug` is the blog tag slug, and `groups` names the registrant groups
   whose tickets may carry it (for example `blog`, `customers`).
2. The owner mints one signup ticket per group:

       POST /api/v1/share/signup-tickets
       {"group": "blog", "topics": ["llm-notes", "field-reports"], "approval": "auto"}

   The answer's `ticket` is shown once. It is not a secret: it sits in the
   blog's page. It only names which topics a signup may ask for, so a
   revoked or expired ticket stops new signups and nothing else.
   `approval` is `auto` (verification joins the topics) or `manual` (the
   owner adds the person); unset takes `server.topics.default_approval`.
3. `server.topics.signup.allowed_origins` lists the blog's origin.

## The request

    POST https://publisher.example.net/ui/auth/signup
    Content-Type: application/json
    Origin: https://blog.example.net

    {
      "email": "reader@example.org",
      "ticket": "<the group's ticket>",
      "topics": ["llm-notes"],
      "challenge_token": "<bot challenge token, when a provider is on>"
    }

- `topics` are blog tag slugs, which equal topic slugs. Omitted or empty
  means every topic on the ticket. A slug the ticket does not carry makes
  the signup send nothing.
- `challenge_token` is required when `server.topics.signup.challenge`
  names a provider (Cloudflare Turnstile); the form widget produces it.

## The answer

`202` with the same body for every well-formed request, whether a mail was
sent or not: unknown, revoked or full tickets, throttled addresses and
failed challenges all look alike, so nothing reveals which tickets and
addresses exist. `400 INVALID_REQUEST` only for malformed JSON or an
invalid email. `429 RATE_LIMITED` with `Retry-After` per client address.
`403 CROSS_ORIGIN_REQUEST` from an origin not on the list.

Show the visitor "check your email" on any 202.

## Limits to design the form around

One confirmation mail per address per hour; a global mail budget per hour
(default 100); a cap on signups started per ticket per confirmation window
(default 500). The confirmation link is single use and valid for
`server.auth.links.verify_ttl` (default 24h).
