/**
 * What the "Add to a playlist" menu says after an album or an artist goes in.
 * Kept apart from the menu so the wording — the only feedback the producer
 * gets on what a whole-record add did — is tested on its own.
 */
export type CollectionAddResult = {
  added: number
  alreadyThere: number
  subject: string
  playlist: {name: string}
}

const tracks = (n: number) => (n === 1 ? '1 track' : `${n} tracks`)

export function collectionAddMessage(result: CollectionAddResult): string {
  const into = result.playlist.name
  if (result.added === 0) {
    return result.alreadyThere === 1
      ? `Its track is already in ${into}.`
      : `All ${result.alreadyThere} tracks are already in ${into}.`
  }
  const already = result.alreadyThere > 0 ? ` (${result.alreadyThere} already there)` : ''
  return `Added ${tracks(result.added)} to ${into}${already}.`
}
