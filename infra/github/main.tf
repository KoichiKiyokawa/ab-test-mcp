locals {
  repository = "ab-test-mcp"

  # GitHub Actions の App ID。同名のチェックを他の App が報告しても通さないために指定します。
  github_actions_app_id = 15368

  # main へのマージ前に成功が必要なチェック（ワークフローのジョブ ID）。
  # paths で絞ったワークフローのジョブを入れると、対象外の PR がマージできなくなります。
  required_checks = [
    "test",     # .github/workflows/ci.yml
    "mutation", # .github/workflows/mutation.yml
  ]
}

# 手動で作成して無効のままだったルールセットを取り込みます。
# state を失った場合も、この import により次の apply で再び取り込まれます。
import {
  to = github_repository_ruleset.main
  id = "ab-test-mcp:29281789"
}

resource "github_repository_ruleset" "main" {
  name        = "pull request"
  repository  = local.repository
  target      = "branch"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["~DEFAULT_BRANCH"]
      exclude = []
    }
  }

  rules {
    deletion                = true
    non_fast_forward        = true
    required_linear_history = true

    pull_request {
      allowed_merge_methods           = ["squash"]
      required_approving_review_count = 0
    }

    required_status_checks {
      dynamic "required_check" {
        for_each = local.required_checks
        content {
          context        = required_check.value
          integration_id = local.github_actions_app_id
        }
      }
    }
  }
}
