import { QueryClient } from '@tanstack/react-query'
import { isUnauthenticatedError } from './helpers'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      refetchOnWindowFocus: true,
      refetchIntervalInBackground: false,
      retry: (failureCount, error) => {
        if (isUnauthenticatedError(error)) return false
        return failureCount < 1
      },
    },
  },
})
