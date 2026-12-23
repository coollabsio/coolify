<!-- The helper texts of the flag listboxes of add.blade.php and show.blade.php. -->
<script lang="ts" module>
    export { buildtimeHelper };

    export const LITERAL_HELPER =
        "Literal means $VARIABLES in the value is kept as the actual characters '$VARIABLES' instead of being resolved from another variable. Useful when your value contains a $ sign.";
</script>

{#snippet buildtimeHelper()}
    Make this variable available during the Docker build process. Useful for build secrets and dependencies.<br><br>A change to a build-time variable needs a new build, because the variable can change the image. A restart cannot apply it. Select <b>Not available during build</b> when only the running application reads the variable. Then a restart applies a change.
{/snippet}
