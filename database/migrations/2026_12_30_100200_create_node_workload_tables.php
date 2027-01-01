<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('node_stacks', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->foreignId('project_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('environment_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('node_cluster_id')->constrained()->cascadeOnDelete();
            $table->string('name');
            $table->string('dns_label', 63);
            $table->string('template')->nullable();
            $table->text('compose_raw');
            $table->json('compose_parsed');
            $table->text('variables')->nullable();
            $table->string('deploy_status')->nullable();
            $table->text('deploy_error')->nullable();
            $table->string('git_repository', 2048)->nullable();
            $table->string('git_branch')->nullable();
            $table->foreignId('github_app_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('private_key_id')->nullable()->constrained()->nullOnDelete();
            $table->string('base_directory', 512)->nullable();
            $table->string('compose_location', 512)->nullable();
            // The commit of the loaded Compose file, then of the last deploy.
            $table->string('commit_sha', 64)->nullable();
            $table->json('compose_changes')->nullable();
            $table->timestamp('deploy_notified_at')->nullable();
            $table->smallInteger('compose_mapping_version')->nullable();
            $table->boolean('is_git_submodules_enabled')->default(true);
            $table->boolean('is_git_lfs_enabled')->default(true);
            $table->boolean('is_git_shallow_clone_enabled')->default(true);
            $table->boolean('is_failover_enabled')->default(true);
            $table->foreignId('gitlab_app_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('gitea_app_id')->nullable()->constrained()->nullOnDelete();
            $table->string('pending_commit_sha', 64)->nullable();
            $table->timestamps();

            $table->unique(['node_cluster_id', 'dns_label']);
        });

        Schema::create('node_stack_deployments', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_stack_id')->constrained()->cascadeOnDelete();
            $table->foreignId('requested_by_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('status', 32);
            $table->string('commit_sha')->nullable();
            $table->text('error')->nullable();
            $table->timestamp('finished_at')->nullable();
            // A push deploy keeps image services without a change running (DeployNodeStackJob::keepsRunningOnPush()).
            $table->boolean('is_push')->default(false);
            $table->timestamps();

            $table->index(['node_stack_id', 'id']);
        });

        Schema::create('node_workloads', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->foreignId('project_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('environment_id')->nullable()->constrained()->nullOnDelete();
            $table->string('resource_type')->nullable();
            $table->unsignedBigInteger('resource_id')->nullable();
            $table->string('name');
            $table->string('internal_dns_name', 63)->nullable();
            $table->string('desired_state')->default('running')->index();
            $table->json('domains')->nullable();
            $table->string('description')->nullable();
            $table->boolean('is_env_sorting_enabled')->default(false);
            $table->boolean('include_coolify_default_variables')->default(true);
            $table->boolean('redact_all_env_values_in_logs')->default(true);
            $table->string('source_type')->default('image');
            $table->string('git_repository', 2048)->nullable();
            $table->string('git_branch')->nullable();
            $table->string('base_directory', 512)->nullable();
            $table->string('dockerfile_location', 512)->nullable();
            $table->json('domain_routes')->nullable();
            $table->string('www_redirect')->default('both');
            $table->boolean('force_https')->default(true);
            $table->boolean('permanent_redirect')->default(true);
            $table->boolean('health_check_enabled')->default(false);
            $table->string('health_check_type')->default('http');
            $table->text('health_check_command')->nullable();
            $table->string('health_check_method')->default('GET');
            $table->string('health_check_scheme')->default('http');
            $table->string('health_check_host')->default('localhost');
            $table->string('health_check_port')->nullable();
            $table->string('health_check_path')->default('/');
            $table->integer('health_check_return_code')->default(200);
            $table->string('health_check_response_text')->nullable();
            $table->integer('health_check_interval')->default(5);
            $table->integer('health_check_timeout')->default(5);
            $table->integer('health_check_retries')->default(10);
            $table->integer('health_check_start_period')->default(5);
            $table->boolean('custom_healthcheck_found')->default(false);
            $table->string('database_type')->nullable();
            $table->foreignId('github_app_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('private_key_id')->nullable()->constrained()->nullOnDelete();
            $table->text('manual_webhook_secret_github')->nullable();
            $table->text('manual_webhook_secret_gitlab')->nullable();
            $table->text('manual_webhook_secret_bitbucket')->nullable();
            $table->text('manual_webhook_secret_gitea')->nullable();
            $table->foreignId('registry_credential_id')->nullable()->constrained()->nullOnDelete();
            $table->string('docker_registry_image_name')->nullable();
            $table->string('docker_registry_image_tag')->nullable();
            $table->text('dockerfile')->nullable();
            $table->foreignId('node_stack_id')->nullable()->constrained()->nullOnDelete();
            $table->string('stack_service')->nullable();
            $table->json('stack_health_check')->nullable();
            $table->string('build_target')->nullable();
            // Restrict: the delete of a parent removes its previews first, so no preview loses its containers.
            $table->foreignId('preview_of_id')->nullable()->constrained('node_workloads')->restrictOnDelete();
            $table->integer('pull_request_id')->nullable();
            $table->string('pull_request_url', 2048)->nullable();
            $table->string('pull_request_ref')->nullable();
            $table->boolean('pull_request_from_fork')->default(false);
            $table->unsignedBigInteger('pull_request_comment_id')->nullable();
            $table->boolean('preview_deployments_enabled')->default(false);
            $table->boolean('fork_preview_deployments_enabled')->default(false);
            $table->string('preview_url_template')->default('{{pr_id}}.{{domain}}');
            $table->boolean('preview_uses_production_values')->default(true);
            $table->string('publish_directory', 512)->nullable();
            $table->boolean('is_auto_deploy_enabled')->default(true);
            $table->boolean('is_auto_cancel_queued_deployments_enabled')->default(true);
            $table->boolean('is_auto_cancel_building_deployments_enabled')->default(false);
            $table->boolean('is_http_basic_auth_enabled')->default(false);
            $table->string('http_basic_auth_username')->nullable();
            // The encrypted password, so the page can show it again, and its bcrypt hash for the routes.
            $table->text('http_basic_auth_password')->nullable();
            $table->string('http_basic_auth_password_hash')->nullable();
            $table->json('ingress_allowed_ips')->nullable();
            $table->json('ingress_request_headers')->nullable();
            $table->json('ingress_response_headers')->nullable();
            $table->boolean('is_gzip_enabled')->default(true);
            $table->boolean('is_stripprefix_enabled')->default(true);
            $table->text('custom_docker_run_options')->nullable();
            $table->text('custom_labels')->nullable();
            $table->boolean('is_gpu_enabled')->default(false);
            // A number or "all". Device IDs replace the count when they are set.
            $table->string('gpu_count')->nullable();
            $table->string('gpu_device_ids')->nullable();
            $table->text('pre_deployment_command')->nullable();
            $table->text('post_deployment_command')->nullable();
            $table->integer('deployment_command_timeout')->default(300);
            $table->boolean('is_git_submodules_enabled')->default(true);
            $table->boolean('is_git_lfs_enabled')->default(true);
            $table->boolean('is_git_shallow_clone_enabled')->default(true);
            $table->text('watch_paths')->nullable();
            $table->boolean('enable_ssl')->default(false);
            $table->string('ssl_mode')->nullable();
            $table->text('ssl_host_names')->nullable();
            $table->boolean('is_failover_enabled')->default(true);
            $table->string('git_commit_sha', 64)->nullable();
            $table->text('file_mounts')->nullable();
            $table->text('database_config')->nullable();
            $table->text('database_init_scripts')->nullable();
            $table->foreignId('gitlab_app_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('gitea_app_id')->nullable()->constrained()->nullOnDelete();
            $table->boolean('is_outbound_enabled')->default(true);
            $table->smallInteger('replicas')->default(1);
            $table->boolean('is_sticky_session_enabled')->default(false);
            $table->string('sticky_session_cookie_name')->nullable();
            $table->integer('sticky_session_max_age')->nullable();
            $table->boolean('is_maintenance_enabled')->default(false);
            $table->text('maintenance_page')->nullable();
            $table->timestamps();

            $table->unique(['node_stack_id', 'stack_service']);
            $table->unique(['preview_of_id', 'pull_request_id']);
            $table->index(['resource_type', 'resource_id']);
        });

        Schema::create('node_workload_revisions', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->string('configuration_hash', 64);
            $table->string('image')->nullable();
            $table->text('configuration');
            $table->text('environment')->nullable();
            $table->text('secrets')->nullable();
            $table->text('file_contents')->nullable();
            $table->timestamps();

            $table->index(['node_workload_id', 'configuration_hash']);
        });

        Schema::create('node_workload_nodes', function (Blueprint $table) {
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_id')->index()->constrained()->cascadeOnDelete();
            $table->string('container_ip')->nullable();
            $table->string('next_container_ip')->nullable();
            $table->smallInteger('instance')->default(1);
            $table->timestamps();

            $table->primary(['node_workload_id', 'node_id', 'instance']);
            $table->unique(['node_id', 'container_ip']);
            $table->unique(['node_id', 'next_container_ip']);
        });

        Schema::create('node_workload_selected_nodes', function (Blueprint $table) {
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_id')->index()->constrained()->cascadeOnDelete();
            $table->timestamps();

            $table->primary(['node_workload_id', 'node_id']);
        });

        Schema::create('node_volumes', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->nullable()->constrained()->cascadeOnDelete();
            // Where the data lives. Null until the first deployment creates the volume.
            $table->foreignId('node_id')->nullable()->constrained()->nullOnDelete();
            $table->string('name');
            $table->string('mount_path', 4096)->nullable();
            // Removed from the configuration; the data stays until the user deletes it.
            $table->timestamp('detached_at')->nullable();
            $table->foreignId('node_stack_id')->nullable()->constrained()->cascadeOnDelete();
            $table->timestamps();

            $table->index(['node_workload_id', 'detached_at']);
        });

        Schema::create('node_volume_copies', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_volume_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->string('state', 16);
            $table->timestamp('delete_after')->nullable();
            // Null: the name of the volume, `coolify-vol-<volume uuid>`.
            $table->string('podman_name')->nullable();
            $table->boolean('kept_from_failed_move')->default(false);
            $table->timestamps();

            $table->unique(['node_volume_id', 'node_id', 'podman_name']);
            $table->index(['state', 'delete_after']);
        });

        Schema::create('node_volume_mounts', function (Blueprint $table) {
            $table->id();
            $table->foreignId('node_volume_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->index()->constrained()->cascadeOnDelete();
            $table->string('mount_path', 4096);
            $table->boolean('read_only')->default(false);
            $table->timestamps();

            $table->unique(['node_volume_id', 'node_workload_id']);
        });

        Schema::create('node_firewall_rules', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_cluster_id')->constrained()->cascadeOnDelete();
            $table->foreignId('source_workload_id')->nullable()->constrained('node_workloads')->cascadeOnDelete();
            $table->foreignId('destination_workload_id')->constrained('node_workloads')->cascadeOnDelete();
            $table->string('protocol', 8);
            $table->integer('port');
            $table->foreignId('source_node_id')->nullable()->constrained('nodes')->cascadeOnDelete();
            $table->timestamps();

            $table->unique(['node_cluster_id', 'source_node_id', 'destination_workload_id', 'protocol', 'port'], 'node_firewall_node_rule_unique');
            $table->unique(['node_cluster_id', 'source_workload_id', 'destination_workload_id', 'protocol', 'port'], 'node_firewall_workload_rule_unique');
        });

        Schema::create('node_published_ports', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_cluster_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->string('protocol', 8);
            $table->integer('host_port');
            $table->integer('container_port');
            $table->json('source_cidrs')->nullable();
            $table->timestamps();

            $table->unique(['node_cluster_id', 'protocol', 'host_port']);
        });

        Schema::create('node_containers', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->nullable()->index()->constrained()->nullOnDelete();
            $table->foreignId('node_workload_revision_id')->nullable()->constrained()->nullOnDelete();
            $table->string('runtime_id');
            $table->string('name');
            $table->string('image');
            $table->string('state')->index();
            $table->string('health_status')->nullable();
            $table->integer('restart_count')->nullable();
            $table->json('ports')->nullable();
            $table->json('labels');
            $table->string('management_state')->index();
            $table->boolean('is_managed')->default(false)->index();
            $table->timestamp('runtime_created_at')->nullable();
            $table->timestamp('runtime_started_at')->nullable();
            $table->timestamp('observed_at');
            $table->integer('exit_code')->nullable();
            $table->timestamps();

            $table->unique(['node_id', 'runtime_id']);
        });

        Schema::create('node_operations', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('node_workload_revision_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('requested_by_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('command_type', 100);
            $table->string('idempotency_key');
            $table->string('status', 32)->default('queued');
            $table->integer('attempt_count')->default(0);
            $table->json('request');
            $table->json('result')->nullable();
            $table->text('error')->nullable();
            $table->timestampTz('dispatched_at')->nullable();
            $table->timestampTz('started_at')->nullable();
            $table->timestampTz('completed_at')->nullable();
            $table->string('notification_group')->nullable()->index();
            $table->timestamp('notified_at')->nullable();
            $table->smallInteger('notification_group_size')->nullable();
            $table->text('sent_request')->nullable();
            $table->json('pending_deployment')->nullable();
            $table->timestamps();

            $table->unique(['node_id', 'idempotency_key']);
            $table->index(['node_id', 'created_at']);
            $table->index(['node_workload_id', 'status']);
            $table->index(['status', 'completed_at']);
        });

        Schema::create('node_workload_events', function (Blueprint $table) {
            $table->id();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_revision_id')->nullable()->constrained()->nullOnDelete();
            $table->string('event_id')->unique();
            $table->string('status');
            $table->text('reason')->nullable();
            $table->timestamp('observed_at');
            $table->timestamps();

            $table->index(['node_workload_id', 'created_at']);
        });

        Schema::create('node_workload_set_entries', function (Blueprint $table) {
            $table->id();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_workload_revision_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_operation_id')->nullable()->constrained()->nullOnDelete();
            $table->string('desired_state');
            $table->string('container_slot');
            $table->string('replaces_slot')->nullable();
            $table->unsignedBigInteger('network_revision')->default(0);
            $table->string('pull_policy')->default('missing');
            $table->boolean('redeploy')->default(false);
            $table->string('entry_hash', 64)->nullable();
            $table->string('status')->nullable();
            $table->text('status_reason')->nullable();
            $table->timestamp('status_at')->nullable();
            $table->smallInteger('instance')->default(1);
            $table->timestamps();

            $table->unique(['node_id', 'node_workload_id', 'instance']);
        });

        Schema::create('node_builds', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            // The builder Node. Null until the build is scheduled.
            $table->foreignId('node_id')->nullable()->constrained()->nullOnDelete();
            // The revision that the build produced.
            $table->foreignId('node_workload_revision_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('requested_by_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('source_type');
            $table->string('git_repository', 2048)->nullable();
            $table->string('git_branch')->nullable();
            $table->string('base_directory', 512)->nullable();
            $table->string('dockerfile_location', 512)->nullable();
            $table->string('commit_sha', 64)->nullable();
            $table->string('image', 2048)->nullable();
            $table->string('image_digest', 71)->nullable();
            $table->string('status')->default('queued');
            $table->text('error')->nullable();
            // RFC 3339 time of the last log line read, for `container.logs` `since`.
            $table->string('log_cursor', 40)->nullable();
            $table->timestamp('started_at')->nullable();
            $table->timestamp('finished_at')->nullable();
            $table->text('dockerfile')->nullable();
            // A stack deploy builds every service first and deploys them in depends_on order itself.
            $table->boolean('skip_deploy')->default(false);
            $table->string('architecture', 32)->nullable();
            $table->boolean('is_webhook')->default(false);
            $table->boolean('is_waiting')->default(false);
            $table->foreignId('node_cluster_id')->nullable()->constrained()->nullOnDelete();
            $table->timestamp('builder_queued_at')->nullable();
            $table->foreignId('node_stack_deployment_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('failover_source_node_id')->nullable()->constrained('nodes')->nullOnDelete();
            $table->timestamps();

            $table->index(['node_cluster_id', 'status', 'node_id']);
            $table->index(['node_id', 'status']);
            $table->index(['node_workload_id', 'status']);
        });

        Schema::create('node_build_log_lines', function (Blueprint $table) {
            $table->id();
            $table->foreignId('node_build_id')->constrained()->cascadeOnDelete();
            $table->timestamp('logged_at', 6);
            $table->text('line');

            $table->index(['node_build_id', 'id']);
        });

        Schema::create('cluster_moves', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->string('source_type');
            $table->unsignedBigInteger('source_id');
            $table->string('source_uuid');
            $table->string('source_name');
            $table->foreignId('node_workload_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('node_cluster_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('requested_by_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('status');
            $table->string('step')->nullable();
            $table->text('error')->nullable();
            $table->text('v4_fqdn')->nullable();
            $table->json('lost_settings')->nullable();
            $table->json('paused_v4_settings')->nullable();
            $table->text('log')->nullable();
            $table->timestamp('completed_at')->nullable();
            $table->timestamp('purge_after')->nullable();
            $table->foreignId('node_stack_id')->nullable()->constrained()->nullOnDelete();
            $table->text('v4_domains')->nullable();
            $table->timestamp('forward_started_at')->nullable();
            $table->timestamp('forward_ended_at')->nullable();
            $table->timestamp('certificates_expire_at')->nullable();
            $table->timestamp('delete_postponed_at')->nullable();
            $table->timestamp('delete_warned_at')->nullable();
            $table->timestamp('certificate_warned_at')->nullable();
            $table->timestamps();

            $table->index(['source_type', 'source_id']);
            $table->index(['status', 'purge_after']);
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('cluster_moves');
        Schema::dropIfExists('node_build_log_lines');
        Schema::dropIfExists('node_builds');
        Schema::dropIfExists('node_workload_set_entries');
        Schema::dropIfExists('node_workload_events');
        Schema::dropIfExists('node_operations');
        Schema::dropIfExists('node_containers');
        Schema::dropIfExists('node_published_ports');
        Schema::dropIfExists('node_firewall_rules');
        Schema::dropIfExists('node_volume_mounts');
        Schema::dropIfExists('node_volume_copies');
        Schema::dropIfExists('node_volumes');
        Schema::dropIfExists('node_workload_selected_nodes');
        Schema::dropIfExists('node_workload_nodes');
        Schema::dropIfExists('node_workload_revisions');
        Schema::dropIfExists('node_workloads');
        Schema::dropIfExists('node_stack_deployments');
        Schema::dropIfExists('node_stacks');
    }
};
