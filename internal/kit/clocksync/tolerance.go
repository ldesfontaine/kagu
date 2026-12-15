package clocksync

import "time"

// AgentClockTolerance : de combien l'heure d'un agent peut s'écarter de celle
// du serveur, avant ou après. Au-delà, la preuve d'une machine est refusée et
// un instant reçu (état, mesure, capture) est dit venir du futur.
const AgentClockTolerance = 5 * time.Minute
