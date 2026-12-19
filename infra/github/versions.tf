terraform {
  required_version = "~> 1.17"

  required_providers {
    github = {
      source  = "integrations/github"
      version = "~> 6.13"
    }
  }
}

# 認証は環境変数 GITHUB_TOKEN で渡します（README の「開発」を参照）。
provider "github" {
  owner = "KoichiKiyokawa"
}
