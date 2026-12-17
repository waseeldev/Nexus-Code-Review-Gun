import frappe
from frappe import _


def get_open_count(customer):
    return frappe.db.count("Sales Invoice", {"customer": customer, "status": "Unpaid", "docstatus": 1})


@frappe.whitelist()
def get_overdue_total(customer):
    """Total outstanding amount of a customer's overdue invoices."""
    frappe.has_permission("Customer", "read", doc=customer, throw=True)
    frappe.has_permission("Sales Invoice", "read", throw=True)
    total = frappe.db.sql(
        """
        SELECT SUM(outstanding_amount)
        FROM `tabSales Invoice`
        WHERE customer = %(customer)s
            AND docstatus = 1
            AND outstanding_amount > 0
            AND due_date < %(today)s
        """,
        {"customer": customer, "today": frappe.utils.today()},
    )[0][0]
    return frappe.utils.flt(total)
