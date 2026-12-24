// The build options of the forms that build a Git repository on a cluster (App\Support\ClusterGitForm).
import type { ListboxOption } from '@/components/ui/Listbox.svelte';

/** ClusterGitForm::defaults(), with the names of the Livewire properties. */
export type ClusterBuild = {
    build_pack: string;
    base_directory: string;
    dockerfileLocation: string;
    publishDirectory: string;
    composeLocation: string;
    stackPlacement: string;
};

/** ClusterResourceCreateController::flowProps() of a Git form. */
export type ClusterGitFlow = {
    deploymentTarget: string;
    deploymentTargets: ListboxOption[];
    defaults: ClusterBuild;
    buildPacks: ListboxOption[];
    composeBuildPack: string;
};
