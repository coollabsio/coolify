<x-emails.layout>
@isset($output)
Scheduled task ({{ $task->name }}) completed successfully with the following output:

<pre>
{{ $output }}
</pre>
@else
Scheduled task ({{ $task->name }}) completed successfully.
@endisset

Click [here]({{ $url }}) to view the task.
</x-emails.layout>
