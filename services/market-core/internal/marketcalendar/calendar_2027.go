package marketcalendar

// Default2027Policy is the regular-session calendar published on 2026-12-22.
// Special sessions are deliberately not inferred from holiday notices.
func Default2027Policy() PolicyConfig {
	holidays := []Holiday{
		{Date: "2027-01-26", Name: "Republic Day"},
		{Date: "2027-03-10", Name: "Id-Ul-Fitr"},
		{Date: "2027-03-22", Name: "Holi"},
		{Date: "2027-03-26", Name: "Good Friday"},
		{Date: "2027-04-14", Name: "Ambedkar Jayanti"},
		{Date: "2027-04-15", Name: "Ram Navami"},
		{Date: "2027-04-19", Name: "Mahavir Jayanti"},
		{Date: "2027-05-17", Name: "Bakri Id"},
		{Date: "2027-06-16", Name: "Muharram"},
		{Date: "2027-10-29", Name: "Diwali Laxmi Pujan (regular session closed; Muhurat timing pending)"},
	}
	return PolicyConfig{
		Version: "exchange-2027-regular-v1",
		Rules:   []SessionRule{},
		CalendarYears: []CalendarYear{
			{CalendarID: "NSE_EQ", Year: 2027, Source: "NSE/CMTR/78111", Holidays: append([]Holiday(nil), holidays...)},
			{CalendarID: "NSE_FO", Year: 2027, Source: "NSE/FAOP/78112", Holidays: append([]Holiday(nil), holidays...)},
			{CalendarID: "BSE_EQ", Year: 2027, Source: "BSE notice 20261222-8", Holidays: append([]Holiday(nil), holidays...)},
			{CalendarID: "BSE_FO", Year: 2027, Source: "BSE notice 20261222-8", Holidays: append([]Holiday(nil), holidays...)},
		},
	}
}
