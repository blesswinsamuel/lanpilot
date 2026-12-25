import { createClient, type Interceptor } from '@connectrpc/connect'
import { createGrpcWebTransport } from '@connectrpc/connect-web'
import { LanpilotService } from '../gen/lanpilot/v1/lanpilot_pb'
import { isUnauthenticatedError } from './helpers'

let onUnauthenticated: (() => void) | null = null

export function setOnUnauthenticated(cb: (() => void) | null) {
  onUnauthenticated = cb
}

const authInterceptor: Interceptor = (next) => async (req) => {
  try {
    return await next(req)
  } catch (err) {
    if (
      isUnauthenticatedError(err) &&
      !req.url.endsWith('/GetAuthStatus') &&
      !req.url.endsWith('/Login')
    ) {
      onUnauthenticated?.()
    }
    throw err
  }
}

const transport = createGrpcWebTransport({
  baseUrl: window.location.origin,
  interceptors: [authInterceptor],
  fetch: (input, init) => fetch(input, { ...init, credentials: 'same-origin' }),
})

export const rpcClient = createClient(LanpilotService, transport)
