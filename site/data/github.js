// Generated from GitHub's REST description (github/rest-api-description, api.github.com.json) by
// plugit-core v0.2.0's own parser and token estimator (core.Load, core.EstimateToolTokens):
// totals for all 1307 tools, every area's totals, and the issues and pulls tools in full.
export const GITHUB = {
 "spec": "GitHub v3 REST API",
 "version": "1.1.4",
 "total": {
  "tools": 1307,
  "tokens": 382073,
  "reads": 675,
  "readTokens": 143738
 },
 "areas": [
  {
   "tag": "repos",
   "tools": 204,
   "reads": 107,
   "tokens": 81059,
   "readTokens": 23377
  },
  {
   "tag": "actions",
   "tools": 200,
   "reads": 100,
   "tokens": 47160,
   "readTokens": 18703
  },
  {
   "tag": "orgs",
   "tools": 116,
   "reads": 57,
   "tokens": 29556,
   "readTokens": 12285
  },
  {
   "tag": "agent-automations",
   "tools": 20,
   "reads": 11,
   "tokens": 24537,
   "readTokens": 2534
  },
  {
   "tag": "issues",
   "tools": 66,
   "reads": 30,
   "tokens": 19442,
   "readTokens": 8504
  },
  {
   "tag": "pulls",
   "tools": 41,
   "reads": 17,
   "tokens": 12613,
   "readTokens": 4564
  },
  {
   "tag": "apps",
   "tools": 37,
   "reads": 22,
   "tokens": 11113,
   "readTokens": 3332
  },
  {
   "tag": "code-security",
   "tools": 20,
   "reads": 9,
   "tokens": 10428,
   "readTokens": 1970
  },
  {
   "tag": "secret-scanning",
   "tools": 23,
   "reads": 10,
   "tokens": 9762,
   "readTokens": 4858
  },
  {
   "tag": "codespaces",
   "tools": 48,
   "reads": 22,
   "tokens": 9713,
   "readTokens": 3679
  },
  {
   "tag": "dependabot",
   "tools": 30,
   "reads": 15,
   "tokens": 9087,
   "readTokens": 5515
  },
  {
   "tag": "users",
   "tools": 55,
   "reads": 29,
   "tokens": 8708,
   "readTokens": 4139
  },
  {
   "tag": "projects",
   "tools": 26,
   "reads": 14,
   "tokens": 8462,
   "readTokens": 3733
  },
  {
   "tag": "copilot",
   "tools": 47,
   "reads": 25,
   "tokens": 7818,
   "readTokens": 3123
  },
  {
   "tag": "code-scanning",
   "tools": 26,
   "reads": 15,
   "tokens": 7652,
   "readTokens": 3945
  },
  {
   "tag": "packages",
   "tools": 27,
   "reads": 15,
   "tokens": 7537,
   "readTokens": 4274
  },
  {
   "tag": "activity",
   "tools": 34,
   "reads": 24,
   "tokens": 6624,
   "readTokens": 5048
  },
  {
   "tag": "teams",
   "tools": 32,
   "reads": 17,
   "tokens": 6577,
   "readTokens": 2980
  },
  {
   "tag": "copilot-spaces",
   "tools": 28,
   "reads": 10,
   "tokens": 6529,
   "readTokens": 1501
  },
  {
   "tag": "security-advisories",
   "tools": 14,
   "reads": 7,
   "tokens": 6307,
   "readTokens": 2815
  },
  {
   "tag": "checks",
   "tools": 12,
   "reads": 6,
   "tokens": 6007,
   "readTokens": 1734
  },
  {
   "tag": "agents",
   "tools": 30,
   "reads": 14,
   "tokens": 5718,
   "readTokens": 2451
  },
  {
   "tag": "billing",
   "tools": 13,
   "reads": 10,
   "tokens": 4582,
   "readTokens": 3173
  },
  {
   "tag": "migrations",
   "tools": 22,
   "reads": 11,
   "tokens": 4273,
   "readTokens": 1743
  },
  {
   "tag": "git",
   "tools": 13,
   "reads": 6,
   "tokens": 3794,
   "readTokens": 1041
  },
  {
   "tag": "reactions",
   "tools": 15,
   "reads": 5,
   "tokens": 3726,
   "readTokens": 1604
  },
  {
   "tag": "private-registries",
   "tools": 6,
   "reads": 3,
   "tokens": 3636,
   "readTokens": 412
  },
  {
   "tag": "gists",
   "tools": 20,
   "reads": 11,
   "tokens": 2948,
   "readTokens": 1739
  },
  {
   "tag": "search",
   "tools": 7,
   "reads": 7,
   "tokens": 2704,
   "readTokens": 2704
  },
  {
   "tag": "interactions",
   "tools": 16,
   "reads": 6,
   "tokens": 2525,
   "readTokens": 700
  },
  {
   "tag": "dependency-graph",
   "tools": 5,
   "reads": 4,
   "tokens": 2031,
   "readTokens": 715
  },
  {
   "tag": "agent-tasks",
   "tools": 5,
   "reads": 4,
   "tokens": 1612,
   "readTokens": 1150
  },
  {
   "tag": "campaigns",
   "tools": 5,
   "reads": 2,
   "tokens": 1581,
   "readTokens": 433
  },
  {
   "tag": "hosted-compute",
   "tools": 6,
   "reads": 3,
   "tokens": 1436,
   "readTokens": 479
  },
  {
   "tag": "oidc",
   "tools": 8,
   "reads": 3,
   "tokens": 1127,
   "readTokens": 318
  },
  {
   "tag": "code-quality",
   "tools": 4,
   "reads": 3,
   "tokens": 1097,
   "readTokens": 670
  },
  {
   "tag": "agent-merge",
   "tools": 3,
   "reads": 1,
   "tokens": 609,
   "readTokens": 175
  },
  {
   "tag": "classroom",
   "tools": 6,
   "reads": 6,
   "tokens": 552,
   "readTokens": 552
  },
  {
   "tag": "licenses",
   "tools": 3,
   "reads": 3,
   "tokens": 405,
   "readTokens": 405
  },
  {
   "tag": "meta",
   "tools": 5,
   "reads": 5,
   "tokens": 287,
   "readTokens": 287
  },
  {
   "tag": "markdown",
   "tools": 2,
   "reads": 0,
   "tokens": 253,
   "readTokens": 0
  },
  {
   "tag": "codes-of-conduct",
   "tools": 2,
   "reads": 2,
   "tokens": 138,
   "readTokens": 138
  },
  {
   "tag": "gitignore",
   "tools": 2,
   "reads": 2,
   "tokens": 130,
   "readTokens": 130
  },
  {
   "tag": "credentials",
   "tools": 1,
   "reads": 0,
   "tokens": 112,
   "readTokens": 0
  },
  {
   "tag": "rate-limit",
   "tools": 1,
   "reads": 1,
   "tokens": 58,
   "readTokens": 58
  },
  {
   "tag": "emojis",
   "tools": 1,
   "reads": 1,
   "tokens": 48,
   "readTokens": 48
  }
 ],
 "tools": [
  {
   "key": "GET /issues",
   "name": "issues_list",
   "method": "GET",
   "path": "/issues",
   "tag": "issues",
   "desc": "List issues assigned to the authenticated user",
   "safety": "read-only",
   "tokens": 513
  },
  {
   "key": "GET /orgs/{org}/issues",
   "name": "issues_list-for-org",
   "method": "GET",
   "path": "/orgs/{org}/issues",
   "tag": "issues",
   "desc": "List organization issues assigned to the authenticated user",
   "safety": "read-only",
   "tokens": 540
  },
  {
   "key": "GET /repos/{owner}/{repo}/assignees",
   "name": "issues_list-assignees",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/assignees",
   "tag": "issues",
   "desc": "List assignees",
   "safety": "read-only",
   "tokens": 217
  },
  {
   "key": "GET /repos/{owner}/{repo}/assignees/{assignee}",
   "name": "issues_check-user-can-be-assigned",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/assignees/{assignee}",
   "tag": "issues",
   "desc": "Check if a user can be assigned",
   "safety": "read-only",
   "tokens": 153
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues",
   "name": "issues_list-for-repo",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues",
   "tag": "issues",
   "desc": "List repository issues",
   "safety": "read-only",
   "tokens": 786
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues",
   "name": "issues_create",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues",
   "tag": "issues",
   "desc": "Create an issue",
   "safety": "write",
   "tokens": 918
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}",
   "name": "issues_get",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}",
   "tag": "issues",
   "desc": "Get an issue",
   "safety": "read-only",
   "tokens": 154
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/issues/{issue_number}",
   "name": "issues_update",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}",
   "tag": "issues",
   "desc": "Update an issue",
   "safety": "write",
   "tokens": 1663
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/artifacts",
   "name": "issues_list-issue-artifacts",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/artifacts",
   "tag": "issues",
   "desc": "List issue artifacts",
   "safety": "read-only",
   "tokens": 288
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/artifacts",
   "name": "issues_create-issue-artifact",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/artifacts",
   "tag": "issues",
   "desc": "Create an issue artifact",
   "safety": "write",
   "tokens": 279
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "name": "issues_delete-issue-artifact",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "tag": "issues",
   "desc": "Delete an issue artifact",
   "safety": "destructive",
   "tokens": 192
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "name": "issues_get-issue-artifact",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "tag": "issues",
   "desc": "Get an issue artifact",
   "safety": "read-only",
   "tokens": 276
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "name": "issues_update-issue-artifact",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/artifacts/{artifact_number}",
   "tag": "issues",
   "desc": "Update an issue artifact",
   "safety": "write",
   "tokens": 286
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/assignees",
   "name": "issues_remove-assignees",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/assignees",
   "tag": "issues",
   "desc": "Remove assignees from an issue",
   "safety": "destructive",
   "tokens": 221
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/assignees",
   "name": "issues_add-assignees",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/assignees",
   "tag": "issues",
   "desc": "Add assignees to an issue",
   "safety": "write",
   "tokens": 366
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/assignees/{assignee}",
   "name": "issues_check-user-can-be-assigned-to-issue",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/assignees/{assignee}",
   "tag": "issues",
   "desc": "Check if a user can be assigned to a issue",
   "safety": "read-only",
   "tokens": 189
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/comments",
   "name": "issues_list-comments",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/comments",
   "tag": "issues",
   "desc": "List issue comments",
   "safety": "read-only",
   "tokens": 304
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/comments",
   "name": "issues_create-comment",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/comments",
   "tag": "issues",
   "desc": "Create an issue comment",
   "safety": "write",
   "tokens": 181
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by",
   "name": "issues_list-dependencies-blocked-by",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by",
   "tag": "issues",
   "desc": "List dependencies an issue is blocked by",
   "safety": "read-only",
   "tokens": 255
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by",
   "name": "issues_add-blocked-by-dependency",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by",
   "tag": "issues",
   "desc": "Add a dependency an issue is blocked by",
   "safety": "write",
   "tokens": 199
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by/{issue_id}",
   "name": "issues_remove-dependency-blocked-by",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocked_by/{issue_id}",
   "tag": "issues",
   "desc": "Remove dependency an issue is blocked by",
   "safety": "destructive",
   "tokens": 201
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocking",
   "name": "issues_list-dependencies-blocking",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/dependencies/blocking",
   "tag": "issues",
   "desc": "List dependencies an issue is blocking",
   "safety": "read-only",
   "tokens": 254
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/events",
   "name": "issues_list-events",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/events",
   "tag": "issues",
   "desc": "List issue events",
   "safety": "read-only",
   "tokens": 245
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "name": "issues_list-issue-field-values-for-issue",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "tag": "issues",
   "desc": "List issue field values for an issue",
   "safety": "read-only",
   "tokens": 257
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "name": "issues_add-issue-field-values",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "tag": "issues",
   "desc": "Add issue field values to an issue",
   "safety": "write",
   "tokens": 459
  },
  {
   "key": "PUT /repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "name": "issues_set-issue-field-values",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/issue-field-values",
   "tag": "issues",
   "desc": "Set issue field values for an issue",
   "safety": "write",
   "tokens": 413
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/issue-field-values/{issue_field_id}",
   "name": "issues_delete-issue-field-value",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/issue-field-values/{issue_field_id}",
   "tag": "issues",
   "desc": "Delete an issue field value from an issue",
   "safety": "destructive",
   "tokens": 199
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/labels",
   "name": "issues_remove-all-labels",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/labels",
   "tag": "issues",
   "desc": "Remove all labels from an issue",
   "safety": "destructive",
   "tokens": 161
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/labels",
   "name": "issues_list-labels-on-issue",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/labels",
   "tag": "issues",
   "desc": "List labels for an issue",
   "safety": "read-only",
   "tokens": 251
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/labels",
   "name": "issues_add-labels",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/labels",
   "tag": "issues",
   "desc": "Add labels to an issue",
   "safety": "write",
   "tokens": 558
  },
  {
   "key": "PUT /repos/{owner}/{repo}/issues/{issue_number}/labels",
   "name": "issues_set-labels",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/labels",
   "tag": "issues",
   "desc": "Set labels for an issue",
   "safety": "write",
   "tokens": 432
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/labels/{name}",
   "name": "issues_remove-label",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/labels/{name}",
   "tag": "issues",
   "desc": "Remove a label from an issue",
   "safety": "destructive",
   "tokens": 171
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/lock",
   "name": "issues_unlock",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/lock",
   "tag": "issues",
   "desc": "Unlock an issue",
   "safety": "destructive",
   "tokens": 154
  },
  {
   "key": "PUT /repos/{owner}/{repo}/issues/{issue_number}/lock",
   "name": "issues_lock",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/lock",
   "tag": "issues",
   "desc": "Lock an issue",
   "safety": "write",
   "tokens": 253
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/parent",
   "name": "issues_get-parent",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/parent",
   "tag": "issues",
   "desc": "Get parent issue",
   "safety": "read-only",
   "tokens": 156
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/relates_to",
   "name": "issues_list-relates-to",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/relates_to",
   "tag": "issues",
   "desc": "List issues related to an issue",
   "safety": "read-only",
   "tokens": 250
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/relates_to",
   "name": "issues_add-relates-to",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/relates_to",
   "tag": "issues",
   "desc": "Add a related issue",
   "safety": "write",
   "tokens": 194
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/relates_to/{issue_id}",
   "name": "issues_remove-relates-to",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/relates_to/{issue_id}",
   "tag": "issues",
   "desc": "Remove a related issue",
   "safety": "destructive",
   "tokens": 189
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/{issue_number}/sub_issue",
   "name": "issues_remove-sub-issue",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/sub_issue",
   "tag": "issues",
   "desc": "Remove sub-issue",
   "safety": "destructive",
   "tokens": 194
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/sub_issues",
   "name": "issues_list-sub-issues",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/sub_issues",
   "tag": "issues",
   "desc": "List sub-issues",
   "safety": "read-only",
   "tokens": 248
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/sub_issues",
   "name": "issues_add-sub-issue",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/sub_issues",
   "tag": "issues",
   "desc": "Add sub-issue",
   "safety": "write",
   "tokens": 248
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/issues/{issue_number}/sub_issues/priority",
   "name": "issues_reprioritize-sub-issue",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/sub_issues/priority",
   "tag": "issues",
   "desc": "Reprioritize sub-issue",
   "safety": "write",
   "tokens": 283
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/suggestions",
   "name": "issues_list-suggestions",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/suggestions",
   "tag": "issues",
   "desc": "List issue suggestions",
   "safety": "read-only",
   "tokens": 354
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/suggestions/{suggestion_id}/approve",
   "name": "issues_approve-suggestion",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/suggestions/{suggestion_id}/approve",
   "tag": "issues",
   "desc": "Approve an issue suggestion",
   "safety": "write",
   "tokens": 191
  },
  {
   "key": "POST /repos/{owner}/{repo}/issues/{issue_number}/suggestions/{suggestion_id}/dismiss",
   "name": "issues_dismiss-suggestion",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/suggestions/{suggestion_id}/dismiss",
   "tag": "issues",
   "desc": "Dismiss an issue suggestion",
   "safety": "write",
   "tokens": 191
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/{issue_number}/timeline",
   "name": "issues_list-events-for-timeline",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/{issue_number}/timeline",
   "tag": "issues",
   "desc": "List timeline events for an issue",
   "safety": "read-only",
   "tokens": 286
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/comments",
   "name": "issues_list-comments-for-repo",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/comments",
   "tag": "issues",
   "desc": "List issue comments for a repository",
   "safety": "read-only",
   "tokens": 362
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/comments/{comment_id}",
   "name": "issues_delete-comment",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/comments/{comment_id}",
   "tag": "issues",
   "desc": "Delete an issue comment",
   "safety": "destructive",
   "tokens": 164
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/comments/{comment_id}",
   "name": "issues_get-comment",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/comments/{comment_id}",
   "tag": "issues",
   "desc": "Get an issue comment",
   "safety": "read-only",
   "tokens": 164
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/issues/comments/{comment_id}",
   "name": "issues_update-comment",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/issues/comments/{comment_id}",
   "tag": "issues",
   "desc": "Update an issue comment",
   "safety": "write",
   "tokens": 188
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/issues/comments/{comment_id}/pin",
   "name": "issues_unpin-comment",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/issues/comments/{comment_id}/pin",
   "tag": "issues",
   "desc": "Unpin an issue comment",
   "safety": "destructive",
   "tokens": 164
  },
  {
   "key": "PUT /repos/{owner}/{repo}/issues/comments/{comment_id}/pin",
   "name": "issues_pin-comment",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/issues/comments/{comment_id}/pin",
   "tag": "issues",
   "desc": "Pin an issue comment",
   "safety": "write",
   "tokens": 164
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/events",
   "name": "issues_list-events-for-repo",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/events",
   "tag": "issues",
   "desc": "List issue events for a repository",
   "safety": "read-only",
   "tokens": 224
  },
  {
   "key": "GET /repos/{owner}/{repo}/issues/events/{event_id}",
   "name": "issues_get-event",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/issues/events/{event_id}",
   "tag": "issues",
   "desc": "Get an issue event",
   "safety": "read-only",
   "tokens": 144
  },
  {
   "key": "GET /repos/{owner}/{repo}/labels",
   "name": "issues_list-labels-for-repo",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/labels",
   "tag": "issues",
   "desc": "List labels for a repository",
   "safety": "read-only",
   "tokens": 223
  },
  {
   "key": "POST /repos/{owner}/{repo}/labels",
   "name": "issues_create-label",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/labels",
   "tag": "issues",
   "desc": "Create a label",
   "safety": "write",
   "tokens": 262
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/labels/{name}",
   "name": "issues_delete-label",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/labels/{name}",
   "tag": "issues",
   "desc": "Delete a label",
   "safety": "destructive",
   "tokens": 139
  },
  {
   "key": "GET /repos/{owner}/{repo}/labels/{name}",
   "name": "issues_get-label",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/labels/{name}",
   "tag": "issues",
   "desc": "Get a label",
   "safety": "read-only",
   "tokens": 139
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/labels/{name}",
   "name": "issues_update-label",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/labels/{name}",
   "tag": "issues",
   "desc": "Update a label",
   "safety": "write",
   "tokens": 323
  },
  {
   "key": "GET /repos/{owner}/{repo}/milestones",
   "name": "issues_list-milestones",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/milestones",
   "tag": "issues",
   "desc": "List milestones",
   "safety": "read-only",
   "tokens": 366
  },
  {
   "key": "POST /repos/{owner}/{repo}/milestones",
   "name": "issues_create-milestone",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/milestones",
   "tag": "issues",
   "desc": "Create a milestone",
   "safety": "write",
   "tokens": 274
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/milestones/{milestone_number}",
   "name": "issues_delete-milestone",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/milestones/{milestone_number}",
   "tag": "issues",
   "desc": "Delete a milestone",
   "safety": "destructive",
   "tokens": 161
  },
  {
   "key": "GET /repos/{owner}/{repo}/milestones/{milestone_number}",
   "name": "issues_get-milestone",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/milestones/{milestone_number}",
   "tag": "issues",
   "desc": "Get a milestone",
   "safety": "read-only",
   "tokens": 161
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/milestones/{milestone_number}",
   "name": "issues_update-milestone",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/milestones/{milestone_number}",
   "tag": "issues",
   "desc": "Update a milestone",
   "safety": "write",
   "tokens": 303
  },
  {
   "key": "GET /repos/{owner}/{repo}/milestones/{milestone_number}/labels",
   "name": "issues_list-labels-for-milestone",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/milestones/{milestone_number}/labels",
   "tag": "issues",
   "desc": "List labels for issues in a milestone",
   "safety": "read-only",
   "tokens": 258
  },
  {
   "key": "GET /user/issues",
   "name": "issues_list-for-authenticated-user",
   "method": "GET",
   "path": "/user/issues",
   "tag": "issues",
   "desc": "List user account issues assigned to the authenticated user",
   "safety": "read-only",
   "tokens": 487
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls",
   "name": "pulls_list",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls",
   "tag": "pulls",
   "desc": "List pull requests",
   "safety": "read-only",
   "tokens": 509
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls",
   "name": "pulls_create",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls",
   "tag": "pulls",
   "desc": "Create a pull request",
   "safety": "write",
   "tokens": 512
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}",
   "name": "pulls_get",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}",
   "tag": "pulls",
   "desc": "Get a pull request",
   "safety": "read-only",
   "tokens": 156
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/pulls/{pull_number}",
   "name": "pulls_update",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}",
   "tag": "pulls",
   "desc": "Update a pull request",
   "safety": "write",
   "tokens": 323
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/artifacts",
   "name": "pulls_list-pull-request-artifacts",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/artifacts",
   "tag": "pulls",
   "desc": "List pull request artifacts",
   "safety": "read-only",
   "tokens": 395
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "name": "pulls_delete-pull-request-artifact",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "tag": "pulls",
   "desc": "Delete a pull request artifact",
   "safety": "destructive",
   "tokens": 350
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "name": "pulls_get-pull-request-artifact",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "tag": "pulls",
   "desc": "Get a pull request artifact",
   "safety": "read-only",
   "tokens": 434
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "name": "pulls_update-pull-request-artifact",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "tag": "pulls",
   "desc": "Update a pull request artifact",
   "safety": "write",
   "tokens": 515
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "name": "pulls_create-or-update-pull-request-artifact",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/artifacts/{identifier}",
   "tag": "pulls",
   "desc": "Create or update a pull request artifact",
   "safety": "write",
   "tokens": 522
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/comments",
   "name": "pulls_list-review-comments",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/comments",
   "tag": "pulls",
   "desc": "List review comments on a pull request",
   "safety": "read-only",
   "tokens": 388
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/comments",
   "name": "pulls_create-review-comment",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/comments",
   "tag": "pulls",
   "desc": "Create a review comment for a pull request",
   "safety": "write",
   "tokens": 926
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/comments/{comment_id}/replies",
   "name": "pulls_create-reply-for-review-comment",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/comments/{comment_id}/replies",
   "tag": "pulls",
   "desc": "Create a reply for a review comment",
   "safety": "write",
   "tokens": 227
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/commits",
   "name": "pulls_list-commits",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/commits",
   "tag": "pulls",
   "desc": "List commits on a pull request",
   "safety": "read-only",
   "tokens": 249
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/copilot-code-review",
   "name": "pulls_request-copilot-code-review",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/copilot-code-review",
   "tag": "pulls",
   "desc": "Request a Copilot code review for a pull request",
   "safety": "write",
   "tokens": 245
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/files",
   "name": "pulls_list-files",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/files",
   "tag": "pulls",
   "desc": "List pull requests files",
   "safety": "read-only",
   "tokens": 248
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/merge",
   "name": "pulls_check-if-merged",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/merge",
   "tag": "pulls",
   "desc": "Check if a pull request has been merged",
   "safety": "read-only",
   "tokens": 164
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/merge",
   "name": "pulls_merge",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/merge",
   "tag": "pulls",
   "desc": "Merge a pull request",
   "safety": "write",
   "tokens": 283
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/merge-async",
   "name": "pulls_merge-async",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/merge-async",
   "tag": "pulls",
   "desc": "Merge a pull request asynchronously",
   "safety": "write",
   "tokens": 505
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/merge-async/{uuid}",
   "name": "pulls_get-merge-async-result",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/merge-async/{uuid}",
   "tag": "pulls",
   "desc": "Get the result of an asynchronous merge",
   "safety": "read-only",
   "tokens": 202
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "name": "pulls_remove-requested-reviewers",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "tag": "pulls",
   "desc": "Remove requested reviewers from a pull request",
   "safety": "destructive",
   "tokens": 247
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "name": "pulls_list-requested-reviewers",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "tag": "pulls",
   "desc": "Get all requested reviewers for a pull request",
   "safety": "read-only",
   "tokens": 168
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "name": "pulls_request-reviewers",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers",
   "tag": "pulls",
   "desc": "Request reviewers for a pull request",
   "safety": "write",
   "tokens": 279
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers/rerequest",
   "name": "pulls_rerequest-reviewers",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/requested_reviewers/rerequest",
   "tag": "pulls",
   "desc": "Rerequest reviewers for a pull request",
   "safety": "write",
   "tokens": 283
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/reviews",
   "name": "pulls_list-reviews",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews",
   "tag": "pulls",
   "desc": "List reviews for a pull request",
   "safety": "read-only",
   "tokens": 249
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/reviews",
   "name": "pulls_create-review",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews",
   "tag": "pulls",
   "desc": "Create a review for a pull request",
   "safety": "write",
   "tokens": 646
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "name": "pulls_delete-pending-review",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "tag": "pulls",
   "desc": "Delete a pending review for a pull request",
   "safety": "destructive",
   "tokens": 193
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "name": "pulls_get-review",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "tag": "pulls",
   "desc": "Get a review for a pull request",
   "safety": "read-only",
   "tokens": 190
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "name": "pulls_update-review",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}",
   "tag": "pulls",
   "desc": "Update a review for a pull request",
   "safety": "write",
   "tokens": 216
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/comments",
   "name": "pulls_list-comments-for-review",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/comments",
   "tag": "pulls",
   "desc": "List comments for a pull request review",
   "safety": "read-only",
   "tokens": 285
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/dismissals",
   "name": "pulls_dismiss-review",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/dismissals",
   "tag": "pulls",
   "desc": "Dismiss a review for a pull request",
   "safety": "write",
   "tokens": 232
  },
  {
   "key": "POST /repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/events",
   "name": "pulls_submit-review",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/reviews/{review_id}/events",
   "tag": "pulls",
   "desc": "Submit a review for a pull request",
   "safety": "write",
   "tokens": 315
  },
  {
   "key": "PUT /repos/{owner}/{repo}/pulls/{pull_number}/update-branch",
   "name": "pulls_update-branch",
   "method": "PUT",
   "path": "/repos/{owner}/{repo}/pulls/{pull_number}/update-branch",
   "tag": "pulls",
   "desc": "Update a pull request branch",
   "safety": "write",
   "tokens": 282
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/comments",
   "name": "pulls_list-review-comments-for-repo",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/comments",
   "tag": "pulls",
   "desc": "List review comments in a repository",
   "safety": "read-only",
   "tokens": 347
  },
  {
   "key": "DELETE /repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "name": "pulls_delete-review-comment",
   "method": "DELETE",
   "path": "/repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "tag": "pulls",
   "desc": "Delete a review comment for a pull request",
   "safety": "destructive",
   "tokens": 170
  },
  {
   "key": "GET /repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "name": "pulls_get-review-comment",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "tag": "pulls",
   "desc": "Get a review comment for a pull request",
   "safety": "read-only",
   "tokens": 170
  },
  {
   "key": "PATCH /repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "name": "pulls_update-review-comment",
   "method": "PATCH",
   "path": "/repos/{owner}/{repo}/pulls/comments/{comment_id}",
   "tag": "pulls",
   "desc": "Update a review comment for a pull request",
   "safety": "write",
   "tokens": 197
  },
  {
   "key": "GET /repos/{owner}/{repo}/stacks",
   "name": "pull-request-stacks_list",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/stacks",
   "tag": "pulls",
   "desc": "List pull request stacks",
   "safety": "read-only",
   "tokens": 248
  },
  {
   "key": "POST /repos/{owner}/{repo}/stacks",
   "name": "pull-request-stacks_create",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/stacks",
   "tag": "pulls",
   "desc": "Create a pull request stack",
   "safety": "write",
   "tokens": 188
  },
  {
   "key": "GET /repos/{owner}/{repo}/stacks/{stack_number}",
   "name": "pull-request-stacks_get",
   "method": "GET",
   "path": "/repos/{owner}/{repo}/stacks/{stack_number}",
   "tag": "pulls",
   "desc": "Get a pull request stack",
   "safety": "read-only",
   "tokens": 162
  },
  {
   "key": "POST /repos/{owner}/{repo}/stacks/{stack_number}/add",
   "name": "pull-request-stacks_add",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/stacks/{stack_number}/add",
   "tag": "pulls",
   "desc": "Add pull requests to a pull request stack",
   "safety": "write",
   "tokens": 227
  },
  {
   "key": "POST /repos/{owner}/{repo}/stacks/{stack_number}/unstack",
   "name": "pull-request-stacks_unstack",
   "method": "POST",
   "path": "/repos/{owner}/{repo}/stacks/{stack_number}/unstack",
   "tag": "pulls",
   "desc": "Remove pull requests from a pull request stack",
   "safety": "write",
   "tokens": 166
  }
 ]
};
