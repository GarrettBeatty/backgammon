#!/usr/bin/env bash
# One-time Google Cloud setup for deploying the backgammon API from GitHub
# Actions. Run it in Google Cloud Shell (https://shell.cloud.google.com):
#
#   bash gcp-setup.sh YOUR_PROJECT_ID
#
# It is safe to run again. It creates:
#   - an Artifact Registry repo for images, keeping only the 3 newest
#     (stays inside the free 0.5 GB of storage)
#   - a runtime service account for Cloud Run with no permissions
#   - a deployer service account that only GitHub Actions for this repo can
#     use, through Workload Identity Federation (no keys to leak)
set -euo pipefail

PROJECT_ID="${1:?usage: bash gcp-setup.sh PROJECT_ID [REGION]}"
REGION="${2:-us-east1}"
GITHUB_REPO="GarrettBeatty/backgammon"

gcloud config set project "$PROJECT_ID" >/dev/null
PROJECT_NUMBER="$(gcloud projects describe "$PROJECT_ID" --format='value(projectNumber)')"
DEPLOYER="github-deployer@$PROJECT_ID.iam.gserviceaccount.com"
RUNTIME="backgammon-runtime@$PROJECT_ID.iam.gserviceaccount.com"

exists() { "$@" >/dev/null 2>&1; }

echo "==> Enabling APIs"
gcloud services enable run.googleapis.com artifactregistry.googleapis.com \
  iam.googleapis.com iamcredentials.googleapis.com sts.googleapis.com

echo "==> Artifact Registry repo"
if ! exists gcloud artifacts repositories describe backgammon --location "$REGION"; then
  gcloud artifacts repositories create backgammon --repository-format docker \
    --location "$REGION" --description "backgammon images"
fi
POLICY="$(mktemp)"
cat > "$POLICY" <<'JSON'
[
  {"name": "keep-newest", "action": {"type": "Keep"}, "mostRecentVersions": {"keepCount": 3}},
  {"name": "delete-rest", "action": {"type": "Delete"}, "condition": {"tagState": "any"}}
]
JSON
gcloud artifacts repositories set-cleanup-policies backgammon --location "$REGION" \
  --policy "$POLICY" --no-dry-run >/dev/null

echo "==> Service accounts"
exists gcloud iam service-accounts describe "$RUNTIME" ||
  gcloud iam service-accounts create backgammon-runtime --display-name "backgammon Cloud Run runtime"
exists gcloud iam service-accounts describe "$DEPLOYER" ||
  gcloud iam service-accounts create github-deployer --display-name "GitHub Actions deployer"

for role in roles/run.admin roles/artifactregistry.writer; do
  gcloud projects add-iam-policy-binding "$PROJECT_ID" --member "serviceAccount:$DEPLOYER" \
    --role "$role" --condition None >/dev/null
done
gcloud iam service-accounts add-iam-policy-binding "$RUNTIME" \
  --member "serviceAccount:$DEPLOYER" --role roles/iam.serviceAccountUser >/dev/null

echo "==> Workload Identity Federation for $GITHUB_REPO"
exists gcloud iam workload-identity-pools describe github --location global ||
  gcloud iam workload-identity-pools create github --location global --display-name "GitHub Actions"
exists gcloud iam workload-identity-pools providers describe backgammon --location global --workload-identity-pool github ||
  gcloud iam workload-identity-pools providers create-oidc backgammon \
    --location global --workload-identity-pool github \
    --issuer-uri "https://token.actions.githubusercontent.com" \
    --attribute-mapping "google.subject=assertion.sub,attribute.repository=assertion.repository" \
    --attribute-condition "assertion.repository == '$GITHUB_REPO'"
gcloud iam service-accounts add-iam-policy-binding "$DEPLOYER" \
  --role roles/iam.workloadIdentityUser \
  --member "principalSet://iam.googleapis.com/projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/attribute.repository/$GITHUB_REPO" >/dev/null

cat <<OUT

Done. Add these as repository variables at
https://github.com/$GITHUB_REPO/settings/variables/actions
(Variables tab, not Secrets; none of them are secret):

  GCP_PROJECT_ID       $PROJECT_ID
  GCP_REGION           $REGION
  GCP_WIF_PROVIDER     projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/providers/backgammon
  GCP_SERVICE_ACCOUNT  $DEPLOYER

The next push to main (or re-running the latest CI run) deploys the API.
OUT
