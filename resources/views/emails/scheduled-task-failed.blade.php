<x-emails.layout>
{{ $title ?? "Scheduled task ({$task->name}) failed." }}

{{ $summary ?? '' }}

@isset($output)
Last error:

<pre>
{{ $output }}
</pre>
@endisset

Click [here]({{ $url }}) to view the task.
</x-emails.layout>
