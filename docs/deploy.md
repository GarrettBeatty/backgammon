# Deploying to Google Cloud (free tier)

The API runs on **Cloud Run**. GitHub Actions builds and deploys it on every
push to `main`, after the tests pass. Everything is set up to stay inside
Google Cloud's always-free limits.

## What "free" covers

Cloud Run's free tier each month includes 180,000 vCPU-seconds, 360,000
GiB-seconds and 2 million requests ([pricing](https://cloud.google.com/run/pricing)).
The server is deployed with 1 vCPU and 256 MiB, scales to zero when nobody is
connected, and runs as a single instance, so:

- You are only billed while **at least one player is connected**. Any number
  of simultaneous games share that time.
- The CPU allowance works out to about **50 hours a month** of "someone is
  online". Memory and requests are far below their limits.
- Connections to a game with no moves for 10 minutes are closed, so a
  forgotten browser tab does not use up the allowance.
- Artifact Registry keeps only the 3 newest images, well under the free 0.5 GB.

Google still requires a billing account on the project, so set the budget
alert below to be emailed before anything could be charged.

## Limits to know about

- Games are kept in memory. They are lost when the server scales to zero
  (after everyone disconnects) or is redeployed.
- A WebSocket lasts at most 60 minutes on Cloud Run. Clients reconnect with
  their token and pick up where they left off.

## One-time setup

1. **Create a project.** Go to
   [console.cloud.google.com/projectcreate](https://console.cloud.google.com/projectcreate),
   name it (for example `backgammon`), and note the **project ID**.
2. **Link billing.** In [Billing](https://console.cloud.google.com/billing),
   link a billing account to the project. New accounts may get free trial
   credit. Free-tier usage is not charged.
3. **Set a budget alert.** In
   [Budgets & alerts](https://console.cloud.google.com/billing/budgets), create
   a budget of **$1** for the project with email alerts at 50%, 90% and 100%.
   This only emails you; it does not stop services.
4. **Run the setup script.** Open
   [scripts/gcp-setup.sh](../scripts/gcp-setup.sh) on GitHub and copy it
   (the copy button on the file view). Open
   [Cloud Shell](https://shell.cloud.google.com), run `cat > gcp-setup.sh`,
   paste, press Ctrl+D, then run:

   ```sh
   bash gcp-setup.sh YOUR_PROJECT_ID
   ```

5. **Add the repository variables** the script prints at
   [Settings → Secrets and variables → Actions → Variables](https://github.com/GarrettBeatty/backgammon/settings/variables/actions).
6. **Deploy.** Re-run the latest CI run on the
   [Actions tab](https://github.com/GarrettBeatty/backgammon/actions), or push
   to `main`. The run summary shows the API's URL. Check it with
   `curl https://YOUR-URL/healthz`.

## Optional variables

| Variable | Default | Meaning |
|---|---|---|
| `GCP_REGION` | `us-east1` | Cloud Run region. |
| `ALLOWED_ORIGINS` | `*` | Browser origins allowed to call the API. Set it to the website's domain once it exists. |
