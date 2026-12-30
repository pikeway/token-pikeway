import { ref, watch, type Ref } from 'vue'

// pikewayUsernameDraft.ts synchronizes clean username drafts while retaining edits
// made after submission or before an external profile refresh.

export function usePikewayUsernameDraft(initialUsername: () => string): {
  username: Ref<string>
  saved: (submitted: string, returned: string) => void
} {
  const username = ref(initialUsername())
  let savedUsername = initialUsername()
  watch(initialUsername, (value) => {
    if (username.value === savedUsername) username.value = value
    savedUsername = value
  })
  return {
    username,
    saved(submitted, returned) {
      if (username.value === submitted) username.value = returned
      savedUsername = returned
    },
  }
}
