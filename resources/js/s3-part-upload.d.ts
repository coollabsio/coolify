export function uploadPartsToS3(
    file: File,
    upload: { partSize: number; parts: Array<{ number: number; url: string }> },
    options?: { onProgress?: (percent: number) => void; signal?: AbortSignal },
): Promise<void>;
