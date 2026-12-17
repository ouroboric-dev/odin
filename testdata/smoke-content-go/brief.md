# Brief: the gallery's version, as an API alone

The gallery's server should tell anyone who asks which version of it is running. The gallery is an API and has
no web app: no web page, no screen.

- The server answers `GET /api/version` with the JSON `{"version": "0.1.0"}`. Any other method gets a 405.

Nothing else: no login, no galleries, no pages.
