/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from '@tanstack/react-router'
import { expect, test } from 'vitest'

import { Route as home } from '@/routes/index'

test('opening the homepage replaces it with sign-in and retains the invitation', async () => {
  const root = createRootRoute()
  const signIn = createRoute({ getParentRoute: () => root, path: '/sign-in' })
  Object.assign(home.options, { getParentRoute: () => root, path: '/' })
  const history = createMemoryHistory({
    initialEntries: ['/about', '/?aff=abc'],
  })
  const router = createRouter({
    routeTree: root.addChildren([home, signIn]),
    history,
  })

  await router.load()

  expect(history.location.href).toBe('/sign-in?aff=abc')
  history.back()
  expect(history.location.href).toBe('/about')
})
