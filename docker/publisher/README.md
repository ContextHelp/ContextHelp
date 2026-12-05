# Publisher instance

A dedicated dpkms that distributes curated topics to self-registered
readers (ADR-089). It holds curated content only, in its own database,
never a personal store. It listens on loopback; the operator's existing
tunnel or proxy exposes it.

## Prepare (nothing here starts a container or opens a route)

From the repository root:

    cp docker/publisher/.env.example docker/publisher/.env
    cp docker/publisher/dpkms-publisher.example.yaml docker/publisher/dpkms-publisher.yaml
    cp docker/dpkms-local.example.yaml docker/publisher/dpkms-local.yaml
    $EDITOR docker/publisher/.env                 # DPKMS_BUS_TOKEN, port
    $EDITOR docker/publisher/dpkms-publisher.yaml # public_url, topics, mail relay

Topics live under `server.topics.items`; a topic's `slug` is the blog tag
slug, and its audience, policy and grant are created from it at start.
Its policy shares objects tagged with the slug, with every field
(content included) unless `fields` narrows it. Load only curated,
tagged content into this instance: an untagged object is never shared,
and a personal store must never be pointed at it.

## Go live (operator steps, in order)

1. Create the owner key against the instance's volume, service stopped:

       docker compose -f docker/publisher/docker-compose.yml --env-file docker/publisher/.env run --rm dpkms auth key create --principal owner --name "publisher admin" --maintenance-override

2. Start: `docker compose -f docker/publisher/docker-compose.yml --env-file docker/publisher/.env up -d`, then
   `curl http://127.0.0.1:18080/health`.
3. Import the curated, tagged content with the ctxt client pointed at
   `http://127.0.0.1:18080` and the owner key.
4. Mint a signup ticket per registrant group (owner key):
   `POST /api/v1/share/signup-tickets` with `{"group":"blog","topics":["llm-notes"],"approval":"auto"}`;
   the answer carries the ticket, shown once. Give it to the blog form.
5. Point the existing tunnel at `127.0.0.1:18080` and add the DNS record
   for `server.public_url`.
6. Smoke test from outside: sign up with an address you control, follow
   the mailed link, then pull:

       curl -H "Authorization: Bearer $READER_KEY" "https://publisher.example.net/api/v1/objects?changed_after=0&status=all&limit=0"

   and confirm only the topic's objects return.

Steps 1 and 2 are local. Steps 4 to 6 make it reachable; do them last.
