// Copies a text, and tells whether that worked. A browser has no clipboard for a page over
// plain HTTP, and can refuse one. So the text should be there to select by hand.
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
