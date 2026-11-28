# Roadmap

| Future work                                         | Prerequisite or design question                                                                                                                          |
| --------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Authorized mobile provider                          | Obtain a permitted upstream integration with an explicit media delivery contract. This work is deferred.           |
| Broader independently downloadable TikTok CDN links | Verify fresh links with separate credential-free clients and complete decodes. Current direct selection is limited to suitable published web candidates. |
| Python SDK and Go client coverage                          | Expand the embeddable Go extractor to cover slides. A future Python SDK can consume the HTTP contract.                                                 |
| Distributed references and horizontal scaling       | Decide how to protect, expire and revoke scoped upstream sessions across replicas before load-balancing asset requests.                                  |
| Optional media caching                              | Measure repeated requests, egress cost and creator permission or revocation requirements before adding persistence.                                      |

Research notes and local experiments are excluded from version control. A clean checkout builds and tests the stable web provider.
