package main

import (
	"errors"
	"flag"
	"os"
	"time"

	"github.com/infccna-hash/Cartograph/internal/snmp"
)

// snmpOptions are the SNMP flags shared by every command that talks to devices.
// Secrets can come from environment variables so they stay out of shell history
// and out of "ps" listings.
type snmpOptions struct {
	version, community               *string
	timeout                          *time.Duration
	retries                          *int
	port                             *uint
	v3User, v3AuthProto, v3PrivProto *string
}

func addSNMPFlags(fs *flag.FlagSet) *snmpOptions {
	return &snmpOptions{
		version:     fs.String("snmp-version", "2c", "SNMP version: 2c or 3"),
		community:   fs.String("community", "", "SNMPv2c read-only community (or CARTOGRAPH_SNMP_COMMUNITY)"),
		timeout:     fs.Duration("snmp-timeout", 2*time.Second, "time to wait for each SNMP answer"),
		retries:     fs.Int("snmp-retries", 1, "SNMP retries per request"),
		port:        fs.Uint("snmp-port", 161, "SNMP UDP port"),
		v3User:      fs.String("v3-user", "", "SNMPv3 user name"),
		v3AuthProto: fs.String("v3-auth", "SHA", "SNMPv3 auth protocol: SHA, SHA256, SHA512, MD5, or \"\" for none (password in CARTOGRAPH_SNMP_AUTH_PASS)"),
		v3PrivProto: fs.String("v3-priv", "AES", "SNMPv3 privacy protocol: AES, AES192, AES256, DES, or \"\" for none (password in CARTOGRAPH_SNMP_PRIV_PASS)"),
	}
}

func (o *snmpOptions) client() (*snmp.Client, error) {
	c := &snmp.Client{Port: uint16(*o.port), Timeout: *o.timeout, Retries: *o.retries}
	switch *o.version {
	case "2c", "2":
		c.Community = *o.community
		if c.Community == "" {
			c.Community = os.Getenv("CARTOGRAPH_SNMP_COMMUNITY")
		}
		if c.Community == "" {
			return nil, errors.New("no SNMP community: use --community or set CARTOGRAPH_SNMP_COMMUNITY")
		}
	case "3":
		if *o.v3User == "" {
			return nil, errors.New("SNMPv3 needs --v3-user")
		}
		c.V3 = &snmp.V3Auth{
			User: *o.v3User, AuthProto: *o.v3AuthProto, PrivProto: *o.v3PrivProto,
			AuthPass: os.Getenv("CARTOGRAPH_SNMP_AUTH_PASS"), PrivPass: os.Getenv("CARTOGRAPH_SNMP_PRIV_PASS"),
		}
		if c.V3.AuthProto != "" && c.V3.AuthPass == "" {
			return nil, errors.New("SNMPv3 auth needs CARTOGRAPH_SNMP_AUTH_PASS (at least 8 characters)")
		}
		if c.V3.PrivProto != "" && c.V3.PrivPass == "" {
			return nil, errors.New("SNMPv3 privacy needs CARTOGRAPH_SNMP_PRIV_PASS (at least 8 characters)")
		}
	default:
		return nil, errors.New("--snmp-version must be 2c or 3")
	}
	return c, nil
}
