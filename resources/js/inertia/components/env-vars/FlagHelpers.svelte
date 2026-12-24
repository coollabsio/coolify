<!-- The helper texts of the flag listboxes of add.blade.php and show.blade.php. -->
<script lang="ts" module>
    export { buildtimeHelper };

    export const LITERAL_HELPER =
        "Literal means $VARIABLES in the value is kept as the actual characters '$VARIABLES' instead of being resolved from another variable. Useful when your value contains a $ sign.";

    /** A variable of a cluster application (show.blade.php $showFileSecret). */
    export const CLUSTER_BUILDTIME_HELPER =
        'Make this variable available during the build. A locked variable or a secret file is a build secret: a Dockerfile reads it only with RUN --mount=type=secret,id=NAME, and it is never a build arg or in the image. Every other variable is a build arg, which ARG reads and which can stay in the image history.';
</script>

{#snippet buildtimeHelper()}
    Make this variable available during the Docker build process. Useful for build secrets and dependencies.<br><br>A change to a build-time variable needs a new build, because the variable can change the image. A restart cannot apply it. Select <b>Not available during build</b> when only the running application reads the variable. Then a restart applies a change.
{/snippet}
