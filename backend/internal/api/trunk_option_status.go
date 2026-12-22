package api

import (
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"openvos/internal/telephony"
)

const trunkOptionLifetime = 2 * time.Minute

type trunkOptionKey struct {
	uri     string
	inbound bool
}

type trunkOptionSample struct {
	at        time.Time
	startedAt int64
	state     string
}

type trunkOptionResults struct {
	mu        sync.Mutex
	samples   map[trunkOptionKey]trunkOptionSample
	nextSweep time.Time
}

func (r *trunkOptionResults) record(key trunkOptionKey, sample trunkOptionSample) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !sample.at.Before(r.nextSweep) {
		for key, previous := range r.samples {
			if sample.at.Sub(previous.at) >= trunkOptionLifetime {
				delete(r.samples, key)
			}
		}
		r.nextSweep = sample.at.Add(trunkOptionLifetime)
	}
	if sample.startedAt >= r.samples[key].startedAt {
		r.samples[key] = sample
	}
}

type trunkOptionStatus struct {
	Registration *telephony.TrunkRegistration `json:"registration,omitempty"`
	Inbound      string                       `json:"inbound,omitempty"`
	Outbound     string                       `json:"outbound,omitempty"`
}

func (r *trunkOptionResults) status(trunks []telephony.Trunk, now time.Time) map[string]trunkOptionStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	knownState := func(ip string, port uint16, proto string, inbound bool) string {
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return ""
		}
		key := trunkOptionKey{uri: telephony.TrunkOptionsURI(netip.AddrPortFrom(addr, port), proto), inbound: inbound}
		if sample := r.samples[key]; now.Sub(sample.at) < trunkOptionLifetime {
			return sample.state
		}
		return ""
	}
	status := make(map[string]trunkOptionStatus)
	for _, trunk := range trunks {
		var item trunkOptionStatus
		if trunk.AllowReceive || trunk.AllowSend {
			item.Inbound = knownState(trunk.SourceIP, trunk.SourcePort, trunk.SourceProto, true)
		}
		if trunk.AllowSend {
			item.Outbound = knownState(trunk.GatewayIP, trunk.GatewayPort, trunk.GatewayProto, false)
		}
		status[strconv.FormatUint(trunk.ID, 10)] = item
	}
	return status
}

func (s server) inboundTrunkOption(c *gin.Context) {
	peer, proto, valid := trunkSource(c)
	if !valid {
		c.Status(http.StatusBadRequest)
		return
	}
	key := trunkOptionKey{uri: telephony.TrunkOptionsURI(peer, proto), inbound: true}
	s.trunkOptions.record(key, trunkOptionSample{at: time.Now(), state: "ok"})
	c.Status(http.StatusNoContent)
}

func (s server) outboundTrunkOption(c *gin.Context) {
	state := c.Param("state")
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 128))
	stamp, uri, found := strings.Cut(string(body), "|")
	startedAt, stampErr := strconv.ParseInt(stamp, 10, 64)
	host, proto, hasTransport := strings.Cut(strings.TrimPrefix(uri, "sip:"), ";transport=")
	peer, peerErr := netip.ParseAddrPort(host)
	now := time.Now()
	if err != nil || !found || stampErr != nil || !hasTransport || !strings.HasPrefix(uri, "sip:") ||
		peerErr != nil || peer.Port() == 0 || peer.Addr().Zone() != "" ||
		(proto != "udp" && proto != "tcp") || (state != "ok" && state != "failed") {
		c.Status(http.StatusBadRequest)
		return
	}
	if startedAt <= now.Unix() && startedAt > now.Add(-trunkOptionLifetime).Unix() {
		key := trunkOptionKey{uri: telephony.TrunkOptionsURI(peer, proto)}
		s.trunkOptions.record(key, trunkOptionSample{at: now, startedAt: startedAt, state: state})
	}
	c.Status(http.StatusNoContent)
}

func (s server) trunkOptionStatus(c *gin.Context) {
	var trunks []telephony.Trunk
	db := s.db.WithContext(c.Request.Context())
	err := db.Where("kind='carrier' AND access_mode='fixed'").Find(&trunks).Error
	if err != nil {
		s.failure(c, err)
		return
	}
	status := s.trunkOptions.status(trunks, time.Now())
	locations, err := telephony.TrunkRegistrations(db, s.opensipsDatabase)
	if err != nil {
		s.failure(c, err)
		return
	}
	for id, location := range locations {
		status[strconv.FormatUint(id, 10)] = trunkOptionStatus{Registration: &location}
	}
	c.JSON(http.StatusOK, status)
}
