/**
 * The avatar step of livewire/profile/index.blade.php and livewire/team/index.blade.php: crops the picture to
 * a centered square on white, scales it to 256 px, and compresses it to JPEG (quality 0.8) before the upload.
 * Rejects when the browser cannot read the file.
 */
export async function squareAvatar(file: File, fileName: string): Promise<File> {
    const url = URL.createObjectURL(file);
    try {
        const image = await new Promise<HTMLImageElement>((resolve, reject) => {
            const element = new Image();
            element.onload = () => resolve(element);
            element.onerror = reject;
            element.src = url;
        });
        const cropSize = Math.min(image.naturalWidth, image.naturalHeight);
        const canvas = document.createElement('canvas');
        canvas.width = 256;
        canvas.height = 256;
        const context = canvas.getContext('2d');
        if (!context) {
            throw new Error('Canvas is not available');
        }
        context.fillStyle = '#ffffff';
        context.fillRect(0, 0, 256, 256);
        context.drawImage(image, (image.naturalWidth - cropSize) / 2, (image.naturalHeight - cropSize) / 2, cropSize, cropSize, 0, 0, 256, 256);
        const blob = await new Promise<Blob>((resolve, reject) => {
            canvas.toBlob((value) => (value ? resolve(value) : reject(new Error('JPEG compression failed'))), 'image/jpeg', 0.8);
        });

        return new File([blob], fileName, { type: 'image/jpeg' });
    } finally {
        URL.revokeObjectURL(url);
    }
}
